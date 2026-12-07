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
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"time"
)

const (
	DefaultDvrDurationSec = 30
	MinDvrDurationSec     = 5
	MaxDvrDurationSec     = 120
	DefaultTheme          = "host"
	DefaultMCPAuthMode    = "auto"
)

// ClampDvrDurationSec normalizes a DVR buffer duration in seconds into [MinDvrDurationSec, MaxDvrDurationSec], defaulting non-positive values to DefaultDvrDurationSec.
func ClampDvrDurationSec(sec int) int {
	if sec <= 0 {
		return DefaultDvrDurationSec
	}
	if sec < MinDvrDurationSec {
		return MinDvrDurationSec
	}
	if sec > MaxDvrDurationSec {
		return MaxDvrDurationSec
	}
	return sec
}

// NormalizeTheme normalizes the UI appearance preference into "host", "light", or "dark".
func NormalizeTheme(theme string) string {
	switch strings.ToLower(strings.TrimSpace(theme)) {
	case "light":
		return "light"
	case "dark":
		return "dark"
	default:
		return DefaultTheme
	}
}

// NormalizeMCPAuthMode normalizes the MCP AI authentication mode into "auto", "vertex", or "apikey".
func NormalizeMCPAuthMode(mode string) string {
	switch strings.ToLower(strings.TrimSpace(mode)) {
	case "vertex", "enterprise", "adc":
		return "vertex"
	case "apikey", "api_key", "api-key":
		return "apikey"
	default:
		return DefaultMCPAuthMode
	}
}

// MCPConfig holds user-configured MCP server runtime overrides saved in playtest-state.json.
// Secret fields like GeminiAPIKey are stored owner-only (0600) and never returned in public views.
type MCPConfig struct {
	AuthMode            string `json:"authMode,omitempty"`
	GoogleCloudProject  string `json:"googleCloudProject,omitempty"`
	GoogleCloudLocation string `json:"googleCloudLocation,omitempty"`
	GeminiAPIKey        string `json:"geminiApiKey,omitempty"`
}

// MCPConfigView is the sanitized, secret-free MCP configuration returned to the Settings UI.
type MCPConfigView struct {
	AuthMode            string `json:"authMode"`
	GoogleCloudProject  string `json:"googleCloudProject"`
	GoogleCloudLocation string `json:"googleCloudLocation"`
	HasGeminiAPIKey     bool   `json:"hasGeminiApiKey"`
}

// Normalize cleans whitespace and coerces AuthMode to a known value.
func (c MCPConfig) Normalize() MCPConfig {
	return MCPConfig{
		AuthMode:            NormalizeMCPAuthMode(c.AuthMode),
		GoogleCloudProject:  strings.TrimSpace(c.GoogleCloudProject),
		GoogleCloudLocation: strings.TrimSpace(c.GoogleCloudLocation),
		GeminiAPIKey:        strings.TrimSpace(c.GeminiAPIKey),
	}
}

// Sanitized returns a secret-free view of MCPConfig safe to return over MCP.
func (c MCPConfig) Sanitized() MCPConfigView {
	norm := c.Normalize()
	return MCPConfigView{
		AuthMode:            norm.AuthMode,
		GoogleCloudProject:  norm.GoogleCloudProject,
		GoogleCloudLocation: norm.GoogleCloudLocation,
		HasGeminiAPIKey:     norm.GeminiAPIKey != "",
	}
}

// MCPConfigUpdate holds partial updates to persisted MCP server settings.
type MCPConfigUpdate struct {
	AuthMode            *string
	GoogleCloudProject  *string
	GoogleCloudLocation *string
	GeminiAPIKey        *string
	ClearGeminiAPIKey   *bool
}

// EnvStatus summarizes read-only Layer 1 host environment configuration for the Settings dialog.
// Secret values (such as API keys) are never populated or returned.
type EnvStatus struct {
	GenAIMode       string `json:"genAiMode"`
	GenAIConfigured bool   `json:"genAiConfigured"`
	GenAIDetail     string `json:"genAiDetail"`
	GoToolchain     string `json:"goToolchain"`
	WasmReady       bool   `json:"wasmReady"`
}

// InspectGoToolchain verifies Go WASM compiler readiness for the read-only Settings status card.
func InspectGoToolchain(ctx context.Context) (goToolchain string, wasmReady bool) {
	goCtx, cancel := context.WithTimeout(ctx, 1500*time.Millisecond)
	defer cancel()

	goBin, err := exec.LookPath("go")
	if err != nil {
		return "Go not found", false
	}

	out, err := exec.CommandContext(goCtx, goBin, "env", "GOVERSION", "GOROOT").Output()
	if err != nil {
		return "Go check failed", false
	}
	lines := strings.Split(strings.TrimSpace(string(out)), "\n")
	goVer := "Go"
	goRoot := ""
	if len(lines) >= 1 && strings.TrimSpace(lines[0]) != "" {
		goVer = strings.TrimSpace(lines[0])
	}
	if len(lines) >= 2 {
		goRoot = strings.TrimSpace(lines[1])
	}

	if goRoot != "" {
		for _, candidate := range []string{
			filepath.Join(goRoot, "lib", "wasm", "wasm_exec.js"),
			filepath.Join(goRoot, "misc", "wasm", "wasm_exec.js"),
		} {
			if st, statErr := os.Stat(candidate); statErr == nil && !st.IsDir() {
				return goVer, true
			}
		}
	}
	return fmt.Sprintf("%s (missing WebAssembly runtime)", goVer), false
}

// PersistedState holds eagerly persisted Playtest preferences because MCP App iframes have no localStorage.
type PersistedState struct {
	LastWorkspace  string    `json:"lastWorkspace"`
	LastPkg        string    `json:"lastPkg"`
	Muted          bool      `json:"muted"`
	DvrDurationSec int       `json:"dvrDurationSec,omitempty"`
	Theme          string    `json:"theme,omitempty"`
	MCPConfig      MCPConfig `json:"mcpConfig,omitempty"`
}

// PersistedStateView is the sanitized projection of PersistedState safe to return over MCP.
type PersistedStateView struct {
	LastWorkspace  string        `json:"lastWorkspace"`
	LastPkg        string        `json:"lastPkg"`
	Muted          bool          `json:"muted"`
	DvrDurationSec int           `json:"dvrDurationSec,omitempty"`
	Theme          string        `json:"theme,omitempty"`
	MCPConfig      MCPConfigView `json:"mcpConfig"`
}

// Sanitized returns a secret-free copy of PersistedState for MCP tool responses.
func (st PersistedState) Sanitized() PersistedStateView {
	return PersistedStateView{
		LastWorkspace:  st.LastWorkspace,
		LastPkg:        st.LastPkg,
		Muted:          st.Muted,
		DvrDurationSec: ClampDvrDurationSec(st.DvrDurationSec),
		Theme:          NormalizeTheme(st.Theme),
		MCPConfig:      st.MCPConfig.Sanitized(),
	}
}

func defaultPersistedState() PersistedState {
	return PersistedState{
		LastPkg:        ".",
		DvrDurationSec: DefaultDvrDurationSec,
		Theme:          DefaultTheme,
		MCPConfig: MCPConfig{
			AuthMode: DefaultMCPAuthMode,
		},
	}
}

func normalizePersistedState(st *PersistedState) {
	if st.LastPkg == "" {
		st.LastPkg = "."
	}
	st.DvrDurationSec = ClampDvrDurationSec(st.DvrDurationSec)
	st.Theme = NormalizeTheme(st.Theme)
	st.MCPConfig = st.MCPConfig.Normalize()
}

type stateStore struct {
	mu       sync.RWMutex
	filePath string
	state    PersistedState
}

func readPersistedStateFile(fp string) (PersistedState, error) {
	st := defaultPersistedState()
	raw, err := os.ReadFile(fp)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return st, nil
		}
		return PersistedState{}, fmt.Errorf("read playtest state %q: %w", fp, err)
	}
	if len(raw) > 0 {
		if err := json.Unmarshal(raw, &st); err != nil {
			return PersistedState{}, fmt.Errorf("decode corrupt playtest state %q: %w", fp, err)
		}
	}
	normalizePersistedState(&st)
	return st, nil
}

func newStateStore(dataDir string) (*stateStore, error) {
	if dataDir == "" {
		return nil, fmt.Errorf("dataDir is required for playtest state store")
	}
	fp := filepath.Join(dataDir, "playtest-state.json")
	st, err := readPersistedStateFile(fp)
	if err != nil {
		return nil, err
	}
	return &stateStore{filePath: fp, state: st}, nil
}

func (s *stateStore) Get() PersistedState {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.state
}

func (s *stateStore) Reload() (PersistedState, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	st, err := readPersistedStateFile(s.filePath)
	if err != nil {
		return PersistedState{}, err
	}
	s.state = st
	return s.state, nil
}

func (s *stateStore) Update(fn func(st *PersistedState)) (PersistedState, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	next := s.state
	fn(&next)
	normalizePersistedState(&next)

	if err := os.MkdirAll(filepath.Dir(s.filePath), 0o700); err != nil {
		return PersistedState{}, fmt.Errorf("create state dir: %w", err)
	}
	payload, err := json.MarshalIndent(next, "", "  ")
	if err != nil {
		return PersistedState{}, fmt.Errorf("marshal playtest state: %w", err)
	}

	tmpFile, err := os.CreateTemp(filepath.Dir(s.filePath), ".playtest-state-*.tmp")
	if err != nil {
		return PersistedState{}, fmt.Errorf("create temp state file: %w", err)
	}
	tmpPath := tmpFile.Name()
	if err := os.Chmod(tmpPath, 0o600); err != nil {
		_ = tmpFile.Close()
		_ = os.Remove(tmpPath)
		return PersistedState{}, fmt.Errorf("chmod temp state file: %w", err)
	}
	if _, err := tmpFile.Write(payload); err != nil {
		_ = tmpFile.Close()
		_ = os.Remove(tmpPath)
		return PersistedState{}, fmt.Errorf("write temp state file: %w", err)
	}
	if err := tmpFile.Close(); err != nil {
		_ = os.Remove(tmpPath)
		return PersistedState{}, fmt.Errorf("close temp state file: %w", err)
	}
	if err := os.Rename(tmpPath, s.filePath); err != nil {
		_ = os.Remove(tmpPath)
		return PersistedState{}, fmt.Errorf("rename temp state file: %w", err)
	}

	s.state = next
	return s.state, nil
}
