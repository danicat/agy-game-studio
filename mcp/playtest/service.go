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
	"crypto/rand"
	"encoding/hex"
	"fmt"
	"log"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"
)

// Config configures the Playtest backend service and its ephemeral loopback WASM runner.
type Config struct {
	DataDir             string
	AppHTMLOverridePath string
	BuildTimeout        time.Duration
}

// Service manages WASM builds, ephemeral HTTP runner serving, capture storage, and persisted UI state.
type Service struct {
	dataDir             string
	appHTMLOverridePath string
	buildTimeout        time.Duration
	token               string

	state *stateStore

	buildsMu      sync.RWMutex
	builds        map[string]wasmBuildRecord
	buildOrder    []string
	latestBuildID string

	listener net.Listener
	httpSrv  *http.Server
	origin   string

	logMu sync.Mutex
}

// NewService initializes persistent storage and binds an ephemeral 127.0.0.1 HTTP server for WASM execution.
func NewService(cfg Config) (*Service, error) {
	dataDir := strings.TrimSpace(cfg.DataDir)
	if dataDir == "" {
		dataDir = filepath.Join(os.TempDir(), fmt.Sprintf("agy-game-studio-data-%d", os.Getuid()))
	}
	absDataDir, err := filepath.Abs(dataDir)
	if err != nil {
		return nil, fmt.Errorf("resolve dataDir %q: %w", dataDir, err)
	}
	if err := os.MkdirAll(absDataDir, 0o700); err != nil {
		return nil, fmt.Errorf("create dataDir %q: %w", absDataDir, err)
	}

	st, err := newStateStore(absDataDir)
	if err != nil {
		return nil, err
	}

	var tokenBytes [32]byte
	if _, err := rand.Read(tokenBytes[:]); err != nil {
		return nil, fmt.Errorf("generate runner token: %w", err)
	}

	timeout := cfg.BuildTimeout
	if timeout <= 0 {
		timeout = defaultBuildTimeout
	}

	svc := &Service{
		dataDir:             absDataDir,
		appHTMLOverridePath: strings.TrimSpace(cfg.AppHTMLOverridePath),
		buildTimeout:        timeout,
		token:               hex.EncodeToString(tokenBytes[:]),
		state:               st,
		builds:              make(map[string]wasmBuildRecord),
	}

	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		return nil, fmt.Errorf("bind ephemeral loopback listener: %w", err)
	}
	svc.listener = ln
	svc.origin = fmt.Sprintf("http://%s", ln.Addr().String())
	svc.httpSrv = &http.Server{
		Handler:           svc.httpHandler(),
		ReadHeaderTimeout: 10 * time.Second,
	}

	go func() {
		_ = svc.httpSrv.Serve(ln)
	}()

	return svc, nil
}

// Origin returns the loopback origin (e.g. http://127.0.0.1:54321) allowed in _meta.ui.csp.frameDomains and connectDomains.
func (s *Service) Origin() string {
	return s.origin
}

// CaptureUploadURL returns the token-free loopback HTTP POST URL for uploading binary captures from the MCP App UI.
// Callers must authenticate requests with the X-Playtest-Token header.
func (s *Service) CaptureUploadURL() string {
	if s.origin == "" {
		return ""
	}
	return fmt.Sprintf("%s/playtest/captures", s.origin)
}

// Token returns the per-process secret required on all HTTP runner requests.
func (s *Service) Token() string {
	return s.token
}

// DataDir returns the persistent data directory path.
func (s *Service) DataDir() string {
	return s.dataDir
}

// LogFilePath returns the persistent Playtest diagnostic log path inside dataDir when configured.
func (s *Service) LogFilePath() string {
	if s == nil || strings.TrimSpace(s.dataDir) == "" {
		return ""
	}
	return filepath.Join(s.dataDir, "playtest.log")
}

func (s *Service) logError(component, format string, args ...any) {
	msg := fmt.Sprintf(format, args...)
	line := fmt.Sprintf("[playtest/%s] %s", component, msg)
	log.Print(line)

	logPath := s.LogFilePath()
	if logPath == "" {
		return
	}

	s.logMu.Lock()
	defer s.logMu.Unlock()

	const maxLogBytes = 1024 * 1024
	if info, err := os.Stat(logPath); err == nil && info.Size() > maxLogBytes {
		_ = os.Remove(logPath)
	}

	f, err := os.OpenFile(logPath, os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o600)
	if err != nil {
		return
	}
	defer func() { _ = f.Close() }()

	_, _ = fmt.Fprintf(f, "%s %s\n", time.Now().UTC().Format(time.RFC3339), line)
}

// GetState returns the current persisted Playtest preferences.
func (s *Service) GetState() PersistedState {
	return s.state.Get()
}

// UpdatePreferences eagerly persists workspace, package, mute, DVR duration, and UI theme settings.
func (s *Service) UpdatePreferences(workspace, pkg *string, muted *bool, dvrDurationSec *int, theme *string) (PersistedState, error) {
	return s.UpdateAllPreferences(workspace, pkg, muted, dvrDurationSec, theme, nil)
}

// UpdateAllPreferences atomically persists Playtest preferences and optional MCP server overrides.
func (s *Service) UpdateAllPreferences(workspace, pkg *string, muted *bool, dvrDurationSec *int, theme *string, mcpUpd *MCPConfigUpdate) (PersistedState, error) {
	var normWS string
	if workspace != nil && strings.TrimSpace(*workspace) != "" {
		w, err := s.ValidateWorkspacePath(*workspace)
		if err != nil {
			return PersistedState{}, err
		}
		normWS = w
	}

	return s.state.Update(func(st *PersistedState) {
		if workspace != nil {
			st.LastWorkspace = normWS
		}
		if pkg != nil {
			trimmed := strings.TrimSpace(*pkg)
			if trimmed == "" {
				trimmed = "."
			}
			st.LastPkg = trimmed
		}
		if muted != nil {
			st.Muted = *muted
		}
		if dvrDurationSec != nil {
			st.DvrDurationSec = ClampDvrDurationSec(*dvrDurationSec)
		}
		if theme != nil {
			st.Theme = NormalizeTheme(*theme)
		}
		if mcpUpd != nil {
			applyMCPConfigUpdate(&st.MCPConfig, *mcpUpd)
		}
	})
}

// UpdateMCPConfig persists partial MCP server configuration overrides.
func (s *Service) UpdateMCPConfig(upd MCPConfigUpdate) (PersistedState, error) {
	return s.state.Update(func(st *PersistedState) {
		applyMCPConfigUpdate(&st.MCPConfig, upd)
	})
}

// ReloadState reloads playtest-state.json fresh from disk into memory.
func (s *Service) ReloadState() (PersistedState, error) {
	st, err := s.state.Reload()
	if err != nil {
		s.logError("mcp", "failed to reload state from disk: %v", err)
		return PersistedState{}, err
	}
	return st, nil
}

func applyMCPConfigUpdate(cfg *MCPConfig, upd MCPConfigUpdate) {
	if upd.AuthMode != nil {
		cfg.AuthMode = NormalizeMCPAuthMode(*upd.AuthMode)
	}
	if upd.GoogleCloudProject != nil {
		cfg.GoogleCloudProject = strings.TrimSpace(*upd.GoogleCloudProject)
	}
	if upd.GoogleCloudLocation != nil {
		cfg.GoogleCloudLocation = strings.TrimSpace(*upd.GoogleCloudLocation)
	}
	if upd.ClearGeminiAPIKey != nil && *upd.ClearGeminiAPIKey {
		cfg.GeminiAPIKey = ""
	}
	if upd.GeminiAPIKey != nil {
		trimmed := strings.TrimSpace(*upd.GeminiAPIKey)
		if trimmed != "" {
			cfg.GeminiAPIKey = trimmed
		}
	}
}

// Close shuts down the ephemeral HTTP bridge cleanly.
func (s *Service) Close() error {
	if s.httpSrv == nil {
		return nil
	}
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	return s.httpSrv.Shutdown(ctx)
}
