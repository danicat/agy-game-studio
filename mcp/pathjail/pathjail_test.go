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

package pathjail

import (
	"os"
	"path/filepath"
	"testing"
)

func TestValidatePathBlocksSystemAndSecrets(t *testing.T) {
	tmp := t.TempDir()
	okFile := filepath.Join(tmp, "assets", "hero.png")
	got, err := ValidatePath(okFile, "")
	if err != nil {
		t.Fatalf("expected temp path to be allowed, got error: %v", err)
	}
	if got != filepath.Clean(okFile) {
		t.Fatalf("expected %q, got %q", okFile, got)
	}

	for _, bad := range []string{
		"/etc/passwd",
		"/private/etc/hosts",
		"/",
		filepath.Join(tmp, ".ssh", "id_rsa"),
		filepath.Join(tmp, ".config", "gcloud", "application_default_credentials.json"),
		"foo\x00bar",
	} {
		if _, err := ValidatePath(bad, ""); err == nil {
			t.Fatalf("expected blocked path %q to fail", bad)
		}
	}

	// Symlink escape to /etc
	link := filepath.Join(tmp, "escape")
	if err := os.Symlink("/etc", link); err == nil {
		if _, err := ValidatePath(filepath.Join(link, "hosts"), ""); err == nil {
			t.Fatalf("expected symlink escape to /etc to fail")
		}
	}
}

func TestValidateSubpathBlocksEscape(t *testing.T) {
	tmp := t.TempDir()
	base := filepath.Join(tmp, "sprites")
	if err := os.MkdirAll(base, 0o755); err != nil {
		t.Fatal(err)
	}
	if _, err := ValidateSubpath(base, "hero.png"); err != nil {
		t.Fatalf("expected relative subpath inside base to pass: %v", err)
	}
	if _, err := ValidateSubpath(base, "../secret.png"); err == nil {
		t.Fatalf("expected ../ escape to fail")
	}
}

func TestSafeFilenamePrefix(t *testing.T) {
	if got, err := SafeFilenamePrefix("hero_anim"); err != nil || got != "hero_anim" {
		t.Fatalf("expected valid prefix, got %q, %v", got, err)
	}
	for _, bad := range []string{"../evil", "a/b", `a\b`, "..", "foo..bar", "x\x00y"} {
		if _, err := SafeFilenamePrefix(bad); err == nil {
			t.Fatalf("expected invalid prefix %q to fail", bad)
		}
	}
}

func TestEnvAllowedRootsOverride(t *testing.T) {
	allowed := t.TempDir()
	other := t.TempDir()
	t.Setenv(EnvAllowedRoots, allowed)

	if _, err := ValidatePath(filepath.Join(allowed, "sprite.png"), ""); err != nil {
		t.Fatalf("expected path inside %s to pass: %v", EnvAllowedRoots, err)
	}
	if _, err := ValidatePath(filepath.Join(other, "sprite.png"), ""); err == nil {
		t.Fatalf("expected path outside %s to be rejected", EnvAllowedRoots)
	}
}

func TestValidatePathAllowsWorktreesAndArbitraryProjectDirs(t *testing.T) {
	fakeHome := t.TempDir()
	t.Setenv("HOME", fakeHome)
	t.Setenv(EnvAllowedRoots, "")

	worktreeDir := filepath.Join(fakeHome, ".gemini", "antigravity", "worktrees", "chibiten", "add_sega_cd_support")
	customDir := filepath.Join(fakeHome, "custom_games", "retro_shooter")
	for _, dir := range []string{worktreeDir, customDir} {
		if err := os.MkdirAll(dir, 0o755); err != nil {
			t.Fatal(err)
		}
		target := filepath.Join(dir, "assets", "laser.wav")
		got, err := ValidatePath(target, "")
		if err != nil {
			t.Fatalf("expected path %q to be allowed without hardcoded allowlist, got error: %v", target, err)
		}
		if got != filepath.Clean(target) {
			t.Fatalf("expected %q, got %q", target, got)
		}
	}
}
