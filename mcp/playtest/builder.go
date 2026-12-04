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

package playtest

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/hex"
	"fmt"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"time"
)

const (
	defaultBuildTimeout = 60 * time.Second
	maxWasmBuilds       = 10
)

var buildIDRegex = regexp.MustCompile(`^[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}$`)

// BuildResult represents either a successful Go WASM build or a structured compilation error (status 422).
type BuildResult struct {
	OK             bool   `json:"ok"`
	Status         int    `json:"status"`
	BuildID        string `json:"buildId,omitempty"`
	Workspace      string `json:"workspace"`
	Pkg            string `json:"pkg"`
	WasmBytes      int64  `json:"wasmBytes,omitempty"`
	DurationMs     int64  `json:"durationMs,omitempty"`
	RunnerURL      string `json:"runnerUrl,omitempty"`
	WasmURL        string `json:"wasmUrl,omitempty"`
	Error          string `json:"error,omitempty"`
	CompilerOutput string `json:"compilerOutput,omitempty"`
	ExitCode       int    `json:"exitCode,omitempty"`
}

type wasmBuildRecord struct {
	buildID   string
	workspace string
	pkg       string
	wasmPath  string
	wasmBytes int64
	createdAt time.Time
}

func newUUID() (string, error) {
	var b [16]byte
	if _, err := rand.Read(b[:]); err != nil {
		return "", fmt.Errorf("generate random build ID: %w", err)
	}
	b[6] = (b[6] & 0x0f) | 0x40
	b[8] = (b[8] & 0x3f) | 0x80
	h := hex.EncodeToString(b[:])
	return fmt.Sprintf("%s-%s-%s-%s-%s", h[0:8], h[8:12], h[12:16], h[16:20], h[20:32]), nil
}

// ResolveWasmExecJsPath locates Go's runtime wasm_exec.js via `go env GOROOT`.
func ResolveWasmExecJsPath(ctx context.Context) (string, error) {
	cmd := exec.CommandContext(ctx, "go", "env", "GOROOT")
	out, err := cmd.Output()
	if err != nil {
		return "", fmt.Errorf("execute \"go env GOROOT\": %w; ensure the Go toolchain is installed and in PATH", err)
	}
	goroot := strings.TrimSpace(string(out))
	if goroot == "" {
		return "", fmt.Errorf("\"go env GOROOT\" returned an empty path")
	}

	candidates := []string{
		filepath.Join(goroot, "lib", "wasm", "wasm_exec.js"),
		filepath.Join(goroot, "misc", "wasm", "wasm_exec.js"),
	}
	for _, candidate := range candidates {
		st, statErr := os.Stat(candidate)
		if statErr == nil && !st.IsDir() {
			return candidate, nil
		}
	}
	return "", fmt.Errorf("Go WASM runtime file \"wasm_exec.js\" not found under GOROOT %q (checked %s)", goroot, strings.Join(candidates, ", "))
}

// CompileGoWasm compiles the target Go package with GOOS=js GOARCH=wasm into dataDir/wasm-cache.
// Compiler errors return BuildResult{OK: false, Status: 422} with err == nil so callers can display the traceback.
func (s *Service) CompileGoWasm(ctx context.Context, workspace, pkg string) (BuildResult, error) {
	resolvedWorkspace, err := s.ValidateWorkspacePath(workspace)
	if err != nil {
		return BuildResult{}, err
	}
	resolvedPkg, err := DiscoverMainPackage(resolvedWorkspace, pkg)
	if err != nil {
		return BuildResult{}, err
	}

	buildCwd := resolvedWorkspace
	buildTargetPkg := resolvedPkg
	if resolvedPkg != "." {
		if _, err := os.Stat(filepath.Join(resolvedWorkspace, "go.mod")); os.IsNotExist(err) {
			candidateModDir := filepath.Join(resolvedWorkspace, filepath.FromSlash(resolvedPkg))
			if _, subErr := os.Stat(filepath.Join(candidateModDir, "go.mod")); subErr == nil {
				buildCwd = candidateModDir
				buildTargetPkg = "."
			}
		}
	}

	cacheDir := filepath.Join(s.dataDir, "wasm-cache")
	if err := os.MkdirAll(cacheDir, 0o700); err != nil {
		return BuildResult{}, fmt.Errorf("create wasm cache dir %q: %w", cacheDir, err)
	}

	buildID, err := newUUID()
	if err != nil {
		return BuildResult{}, err
	}
	outputWasmPath := filepath.Join(cacheDir, buildID+".wasm")

	timeout := s.buildTimeout
	if timeout <= 0 {
		timeout = defaultBuildTimeout
	}
	buildCtx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()

	startTime := time.Now()
	cmd := exec.CommandContext(buildCtx, "go", "build", "-o", outputWasmPath, buildTargetPkg)
	cmd.Dir = buildCwd
	cmd.Env = append(os.Environ(), "GOOS=js", "GOARCH=wasm")

	var stdout, stderr bytes.Buffer
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr

	runErr := cmd.Run()
	durationMs := time.Since(startTime).Milliseconds()

	if runErr != nil {
		_ = os.Remove(outputWasmPath)
		combined := strings.TrimSpace(stderr.String())
		if combined == "" {
			combined = strings.TrimSpace(stdout.String())
		}
		if buildCtx.Err() == context.DeadlineExceeded {
			return BuildResult{}, fmt.Errorf("Go WASM compilation timed out after %s in %q (%s): %s", timeout, resolvedWorkspace, resolvedPkg, combined)
		}
		if buildCtx.Err() == context.Canceled {
			return BuildResult{}, fmt.Errorf("Go WASM compilation canceled: %w", buildCtx.Err())
		}
		exitCode := 1
		if exitErr, ok := runErr.(*exec.ExitError); ok {
			exitCode = exitErr.ExitCode()
		} else {
			return BuildResult{}, fmt.Errorf("failed to execute \"go build\": %w", runErr)
		}
		if combined == "" {
			combined = fmt.Sprintf("go build exited with code %d", exitCode)
		}
		return BuildResult{
			OK:             false,
			Status:         422,
			Workspace:      resolvedWorkspace,
			Pkg:            resolvedPkg,
			Error:          "Go WASM compilation failed",
			CompilerOutput: combined,
			ExitCode:       exitCode,
		}, nil
	}

	st, err := os.Stat(outputWasmPath)
	if err != nil {
		return BuildResult{}, fmt.Errorf("go build exited 0 but output WASM file missing at %q: %w", outputWasmPath, err)
	}

	rec := wasmBuildRecord{
		buildID:   buildID,
		workspace: resolvedWorkspace,
		pkg:       resolvedPkg,
		wasmPath:  outputWasmPath,
		wasmBytes: st.Size(),
		createdAt: time.Now(),
	}

	s.buildsMu.Lock()
	s.builds[buildID] = rec
	s.buildOrder = append(s.buildOrder, buildID)
	s.latestBuildID = buildID
	for len(s.buildOrder) > maxWasmBuilds {
		oldest := s.buildOrder[0]
		s.buildOrder = s.buildOrder[1:]
		if oldRec, exists := s.builds[oldest]; exists {
			delete(s.builds, oldest)
			if oldRec.wasmPath != "" {
				_ = os.Remove(oldRec.wasmPath)
			}
		}
	}
	s.buildsMu.Unlock()

	_, _ = s.state.Update(func(st *PersistedState) {
		st.LastWorkspace = resolvedWorkspace
		st.LastPkg = resolvedPkg
	})

	tok := url.QueryEscape(s.token)
	bid := url.QueryEscape(buildID)
	return BuildResult{
		OK:         true,
		Status:     200,
		BuildID:    buildID,
		Workspace:  resolvedWorkspace,
		Pkg:        resolvedPkg,
		WasmBytes:  st.Size(),
		DurationMs: durationMs,
		RunnerURL:  fmt.Sprintf("%s/playtest/runner?buildId=%s&token=%s", s.Origin(), bid, tok),
		WasmURL:    fmt.Sprintf("%s/playtest/wasm?buildId=%s", s.Origin(), bid),
	}, nil
}

func (s *Service) resolveCompiledWasm(buildID string) (wasmBuildRecord, error) {
	id := strings.TrimSpace(strings.ToLower(buildID))
	if id != "" {
		if !buildIDRegex.MatchString(id) {
			return wasmBuildRecord{}, fmt.Errorf("invalid buildId %q: must be a valid UUID", buildID)
		}
		s.buildsMu.RLock()
		rec, ok := s.builds[id]
		s.buildsMu.RUnlock()
		if ok {
			if _, err := os.Stat(rec.wasmPath); err == nil {
				return rec, nil
			}
		}
		diskPath := filepath.Join(s.dataDir, "wasm-cache", id+".wasm")
		if st, err := os.Stat(diskPath); err == nil && !st.IsDir() {
			return wasmBuildRecord{
				buildID:   id,
				wasmPath:  diskPath,
				wasmBytes: st.Size(),
			}, nil
		}
		return wasmBuildRecord{}, fmt.Errorf("compiled WASM binary not found for buildId %q", buildID)
	}

	s.buildsMu.RLock()
	latest := s.latestBuildID
	rec, ok := s.builds[latest]
	s.buildsMu.RUnlock()
	if ok {
		if _, err := os.Stat(rec.wasmPath); err == nil {
			return rec, nil
		}
	}
	return wasmBuildRecord{}, fmt.Errorf("no compiled WASM binary available; run playtest_build first")
}
