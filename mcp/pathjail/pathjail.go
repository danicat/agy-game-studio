// Copyright 2026 Google LLC
//
// Licensed under the Apache License, Version 2.0 (the "License");
// you may not use this file except in compliance with the License.
// You may obtain a copy of the License at
//
//     http://www.apache.org/licenses/LICENSE-2.0
//
// Unless required by applicable law or agreed to in writing, software
// distributed under the License is distributed on an "AS IS" BASIS,
// WITHOUT WARRANTIES OR CONDITIONS OF ANY KIND, either express or implied.
// See the License for the specific language governing permissions and
// limitations under the License.

// Package pathjail enforces workspace-root path confinement, symlink escape
// detection, and system/credential directory blocking across all MCP tools.
package pathjail

import (
	"fmt"
	"net/url"
	"os"
	"path/filepath"
	"strings"
)

var blockedSystemPrefixes = []string{
	"/etc",
	"/private/etc",
	"/var/root",
	"/private/var/root",
	"/root",
	"/proc",
	"/sys",
	"/dev",
	"/system",
	"/library",
	"/usr",
	"/sbin",
	"/bin",
	"/boot",
	"c:/windows",
	"c:/program files",
	"c:/program files (x86)",
	"c:/programdata",
}

var blockedSecretSegments = map[string]struct{}{
	".ssh":             {},
	".gnupg":           {},
	".aws":             {},
	".kube":            {},
	".docker":          {},
	".azure":           {},
	".gcp":             {},
	".npmrc":           {},
	".netrc":           {},
	".git-credentials": {},
	"keychains":        {},
}

var safeHomeSubdirs = []string{
	"projects",
	"Projects",
	"Documents",
	"Desktop",
	"Downloads",
	"src",
	"dev",
	"code",
	"go",
	"work",
	"workspace",
	"workspaces",
}

// SafeHomeSubdirs returns the list of standard user project subdirectories under $HOME.
func SafeHomeSubdirs() []string {
	out := make([]string, len(safeHomeSubdirs))
	copy(out, safeHomeSubdirs)
	return out
}

// NormalizePath converts a local path, ~/path, or file:// URI into a cleaned absolute filesystem path.
// Relative paths are resolved against baseDir when non-empty, otherwise against the current working directory.
func NormalizePath(input, baseDir string) (string, error) {
	trimmed := strings.TrimSpace(input)
	if trimmed == "" {
		return "", fmt.Errorf("missing or empty path")
	}
	if strings.ContainsRune(trimmed, 0) {
		return "", fmt.Errorf("invalid path: null byte detected")
	}

	if strings.HasPrefix(trimmed, "file://") {
		parsed, err := url.Parse(trimmed)
		if err != nil || parsed.Scheme != "file" {
			return "", fmt.Errorf("invalid file:// URI %q", trimmed)
		}
		if parsed.Host != "" && parsed.Host != "localhost" {
			return "", fmt.Errorf("invalid file:// URI %q: unsupported host %q", trimmed, parsed.Host)
		}
		p, err := url.PathUnescape(parsed.Path)
		if err != nil {
			return "", fmt.Errorf("invalid file:// URI %q: %w", trimmed, err)
		}
		if p == "" {
			return "", fmt.Errorf("invalid file:// URI %q: empty path", trimmed)
		}
		return filepath.Clean(p), nil
	}

	if trimmed == "~" || strings.HasPrefix(trimmed, "~/") || strings.HasPrefix(trimmed, "~\\") {
		home, err := os.UserHomeDir()
		if err != nil {
			return "", fmt.Errorf("resolve home directory: %w", err)
		}
		if trimmed == "~" {
			return filepath.Clean(home), nil
		}
		trimmed = filepath.Join(home, trimmed[2:])
	}

	if !filepath.IsAbs(trimmed) && strings.TrimSpace(baseDir) != "" {
		baseAbs, err := filepath.Abs(strings.TrimSpace(baseDir))
		if err != nil {
			return "", fmt.Errorf("resolve base directory %q: %w", baseDir, err)
		}
		return filepath.Clean(filepath.Join(baseAbs, trimmed)), nil
	}

	abs, err := filepath.Abs(trimmed)
	if err != nil {
		return "", fmt.Errorf("resolve absolute path %q: %w", trimmed, err)
	}
	return filepath.Clean(abs), nil
}

// IsWithinDir reports whether candidate is equal to or nested inside root.
func IsWithinDir(candidate, root string) bool {
	rel, err := filepath.Rel(root, candidate)
	if err != nil {
		return false
	}
	return rel == "." || (rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator)))
}

// IsWithinAnyRoot reports whether candidate is inside at least one root.
func IsWithinAnyRoot(candidate string, roots []string) bool {
	for _, root := range roots {
		if IsWithinDir(candidate, root) {
			return true
		}
	}
	return false
}

// IsBlockedSystemPath reports whether candidate points to filesystem root, bare $HOME,
// OS system directories, or sensitive credential/secret directories.
func IsBlockedSystemPath(candidate string) bool {
	cleaned := filepath.Clean(strings.TrimSpace(candidate))
	if cleaned == "" {
		return true
	}

	// Block filesystem root
	if filepath.Dir(cleaned) == cleaned {
		return true
	}

	// Block bare $HOME (both raw and symlink-resolved)
	if home, err := os.UserHomeDir(); err == nil && strings.TrimSpace(home) != "" {
		cleanHome := filepath.Clean(home)
		if cleaned == cleanHome {
			return true
		}
		if realHome, err := filepath.EvalSymlinks(cleanHome); err == nil && cleaned == filepath.Clean(realHome) {
			return true
		}
	}

	slashed := strings.ToLower(filepath.ToSlash(cleaned))
	for _, prefix := range blockedSystemPrefixes {
		if slashed == prefix || strings.HasPrefix(slashed, prefix+"/") {
			return true
		}
	}

	// Block sensitive credential/secret directories anywhere in the path
	segments := strings.Split(slashed, "/")
	for i, seg := range segments {
		if _, blocked := blockedSecretSegments[seg]; blocked {
			return true
		}
		if seg == ".config" && i+1 < len(segments) && segments[i+1] == "gcloud" {
			return true
		}
	}
	return false
}

// EnvAllowedRoots is an optional path-list environment variable (colon-separated on Unix,
// semicolon-separated on Windows) that overrides the default project directory allowlist.
const EnvAllowedRoots = "AGY_GAME_STUDIO_ALLOWED_ROOTS"

// AllowedRoots builds the trusted filesystem root allowlist.
// When AGY_GAME_STUDIO_ALLOWED_ROOTS is set, only those configured directories (plus trusted
// extraRoots such as plugin dataDir) are allowed. Otherwise, standard user project subdirs,
// TempDir, CWD, and extraRoots are allowed. Blocked system/credential paths are never added.
func AllowedRoots(extraRoots ...string) []string {
	var roots []string
	seen := make(map[string]struct{})
	addRoot := func(p string) {
		if strings.TrimSpace(p) == "" {
			return
		}
		clean := filepath.Clean(p)
		if IsBlockedSystemPath(clean) {
			return
		}
		if _, exists := seen[clean]; !exists {
			seen[clean] = struct{}{}
			roots = append(roots, clean)
		}
		if realP, err := filepath.EvalSymlinks(clean); err == nil {
			realClean := filepath.Clean(realP)
			if !IsBlockedSystemPath(realClean) {
				if _, exists := seen[realClean]; !exists {
					seen[realClean] = struct{}{}
					roots = append(roots, realClean)
				}
			}
		}
	}

	if envVal := strings.TrimSpace(os.Getenv(EnvAllowedRoots)); envVal != "" {
		for _, entry := range filepath.SplitList(envVal) {
			if norm, err := NormalizePath(entry, ""); err == nil {
				addRoot(norm)
			}
		}
		for _, extra := range extraRoots {
			if norm, err := NormalizePath(extra, ""); err == nil {
				addRoot(norm)
			}
		}
		return roots
	}

	if home, err := os.UserHomeDir(); err == nil && strings.TrimSpace(home) != "" {
		for _, sub := range safeHomeSubdirs {
			subPath := filepath.Join(home, sub)
			if st, err := os.Stat(subPath); err == nil && st.IsDir() {
				addRoot(subPath)
			}
		}
	}
	addRoot(os.TempDir())
	if cwd, err := os.Getwd(); err == nil {
		addRoot(cwd)
	}
	for _, extra := range extraRoots {
		if norm, err := NormalizePath(extra, ""); err == nil {
			addRoot(norm)
		}
	}
	return roots
}

// evalSymlinksClosest resolves symlinks on the deepest existing ancestor of path
// and re-appends any non-existent trailing path segments (for output files/dirs).
func evalSymlinksClosest(path string) (string, error) {
	cleaned := filepath.Clean(path)
	if resolved, err := filepath.EvalSymlinks(cleaned); err == nil {
		return filepath.Clean(resolved), nil
	}

	var tail []string
	cur := cleaned
	for {
		parent := filepath.Dir(cur)
		if parent == cur {
			return cleaned, nil
		}
		tail = append(tail, filepath.Base(cur))
		cur = parent
		if resolved, err := filepath.EvalSymlinks(cur); err == nil {
			parts := make([]string, 0, 1+len(tail))
			parts = append(parts, filepath.Clean(resolved))
			for i := len(tail) - 1; i >= 0; i-- {
				parts = append(parts, tail[i])
			}
			return filepath.Clean(filepath.Join(parts...)), nil
		}
	}
}

// ValidatePath normalizes rawPath (relative to baseDir when non-empty) and verifies
// both the cleaned path and its symlink-resolved path are inside AllowedRoots and not blocked.
func ValidatePath(rawPath, baseDir string, extraRoots ...string) (string, error) {
	norm, err := NormalizePath(rawPath, baseDir)
	if err != nil {
		return "", err
	}
	if IsBlockedSystemPath(norm) {
		return "", fmt.Errorf("access denied: path %q is a blocked system or credential path", norm)
	}
	roots := AllowedRoots(extraRoots...)
	if !IsWithinAnyRoot(norm, roots) {
		return "", fmt.Errorf("access denied: path %q is outside allowed workspace directories", norm)
	}
	realPath, err := evalSymlinksClosest(norm)
	if err != nil {
		return "", fmt.Errorf("resolve path %q: %w", norm, err)
	}
	if IsBlockedSystemPath(realPath) {
		return "", fmt.Errorf("access denied: resolved path %q is a blocked system or credential path", realPath)
	}
	if !IsWithinAnyRoot(realPath, roots) {
		return "", fmt.Errorf("access denied: resolved path %q escapes allowed workspace directories", realPath)
	}
	return norm, nil
}

// ValidateSubpath validates rawPath relative to baseDir and additionally enforces
// that the resolved path (including symlinks) does not escape baseDir.
func ValidateSubpath(baseDir, rawPath string, extraRoots ...string) (string, error) {
	normBase, err := ValidatePath(baseDir, "", extraRoots...)
	if err != nil {
		return "", err
	}
	normTarget, err := ValidatePath(rawPath, normBase, extraRoots...)
	if err != nil {
		return "", err
	}
	if !IsWithinDir(normTarget, normBase) {
		return "", fmt.Errorf("access denied: path %q escapes base directory %q", rawPath, normBase)
	}
	realBase, err := evalSymlinksClosest(normBase)
	if err != nil {
		return "", fmt.Errorf("resolve base directory %q: %w", normBase, err)
	}
	realTarget, err := evalSymlinksClosest(normTarget)
	if err != nil {
		return "", fmt.Errorf("resolve target path %q: %w", normTarget, err)
	}
	if !IsWithinDir(realTarget, realBase) {
		return "", fmt.Errorf("access denied: symlink path %q escapes base directory %q", rawPath, normBase)
	}
	return normTarget, nil
}

// SafeFilenamePrefix validates a filename prefix such as gifPrefix so it cannot
// perform directory traversal or write outside its target directory.
func SafeFilenamePrefix(prefix string) (string, error) {
	trimmed := strings.TrimSpace(prefix)
	if trimmed == "" {
		return "", nil
	}
	if strings.ContainsRune(trimmed, 0) {
		return "", fmt.Errorf("invalid filename prefix: null byte detected")
	}
	if strings.ContainsAny(trimmed, `/\`) || trimmed == "." || trimmed == ".." || strings.Contains(trimmed, "..") {
		return "", fmt.Errorf("access denied: invalid filename prefix %q (path separators and '..' are not allowed)", prefix)
	}
	return trimmed, nil
}
