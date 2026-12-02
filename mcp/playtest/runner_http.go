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
	"crypto/subtle"
	"encoding/json"
	"fmt"
	"io"
	"mime"
	"net/http"
	"net/url"
	"os"
	"strconv"
	"strings"
)

const runnerCSPHeader = "default-src 'self' 'unsafe-inline' 'wasm-unsafe-eval' data: blob:; img-src 'self' data: blob:; media-src 'self' data: blob:; connect-src 'self';"

const (
	runnerCfgPlaceholder      = "__RUNNER_CFG_JSON__"
	runnerWasmExecPlaceholder = "<!-- __WASM_EXEC_SCRIPT__ -->"
)

func (s *Service) httpHandler() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("/playtest/runner", s.handleRunnerHTML)
	mux.HandleFunc("/playtest/wasm", s.handleWasmBinary)
	mux.HandleFunc("/playtest/captures", s.handleCaptureUpload)
	return mux
}

func setCaptureCORSHeaders(w http.ResponseWriter) {
	w.Header().Set("Access-Control-Allow-Origin", "*")
	w.Header().Set("Access-Control-Allow-Methods", "POST, OPTIONS")
	w.Header().Set("Access-Control-Allow-Headers", "Content-Type, X-Playtest-Token")
	w.Header().Set("Cache-Control", "no-store")
}

func writeJSONError(w http.ResponseWriter, status int, msg string) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(map[string]string{"error": msg})
}

func (s *Service) hasValidToken(provided string) bool {
	return provided != "" && subtle.ConstantTimeCompare([]byte(provided), []byte(s.token)) == 1
}

func (s *Service) handleCaptureUpload(w http.ResponseWriter, r *http.Request) {
	setCaptureCORSHeaders(w)
	if r.Method == http.MethodOptions {
		w.WriteHeader(http.StatusNoContent)
		return
	}
	if r.Method != http.MethodPost {
		s.logError("capture-upload", "method not allowed: %s", r.Method)
		writeJSONError(w, http.StatusMethodNotAllowed, "Method Not Allowed")
		return
	}
	provided := strings.TrimSpace(r.Header.Get("X-Playtest-Token"))
	if !s.hasValidToken(provided) {
		s.logError("capture-upload", "forbidden request from %s: invalid or missing X-Playtest-Token header", r.RemoteAddr)
		writeJSONError(w, http.StatusForbidden, "Forbidden: invalid capture upload token")
		return
	}

	rawBody, err := io.ReadAll(io.LimitReader(r.Body, maxCaptureBytes+1))
	if err != nil {
		s.logError("capture-upload", "failed reading request body: %v", err)
		writeJSONError(w, http.StatusBadRequest, fmt.Sprintf("read capture upload body: %v", err))
		return
	}
	if len(rawBody) > maxCaptureBytes {
		s.logError("capture-upload", "capture payload exceeded %d byte limit", maxCaptureBytes)
		writeJSONError(w, http.StatusRequestEntityTooLarge, fmt.Sprintf("capture payload exceeds %d byte limit", maxCaptureBytes))
		return
	}

	q := r.URL.Query()
	filename := strings.TrimSpace(q.Get("filename"))
	mimeType := mimeForFilename(filename)
	if ct := strings.TrimSpace(r.Header.Get("Content-Type")); ct != "" {
		if mediaType, _, parseErr := mime.ParseMediaType(ct); parseErr == nil {
			switch mediaType {
			case "video/mp4", "image/png", "image/gif", "image/webp", "image/jpeg":
				mimeType = mediaType
			}
		}
	}

	out, err := s.SaveCaptureBytes(filename, mimeType, rawBody)
	if err != nil {
		s.logError("capture-upload", "SaveCaptureBytes(filename=%q, mime=%q, bytes=%d) failed: %v", filename, mimeType, len(rawBody), err)
		writeJSONError(w, http.StatusBadRequest, err.Error())
		return
	}

	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(http.StatusOK)
	_ = json.NewEncoder(w).Encode(out)
}

func (s *Service) authorizeRunnerRequest(w http.ResponseWriter, r *http.Request) bool {
	if r.Method != http.MethodGet && r.Method != http.MethodHead {
		http.Error(w, "Method Not Allowed", http.StatusMethodNotAllowed)
		return false
	}
	provided := strings.TrimSpace(r.Header.Get("X-Playtest-Token"))
	if provided == "" {
		provided = r.URL.Query().Get("token")
	}
	if !s.hasValidToken(provided) {
		http.Error(w, "Forbidden: invalid runner token", http.StatusForbidden)
		return false
	}
	return true
}

func (s *Service) authorizeWasmRequest(w http.ResponseWriter, r *http.Request) bool {
	if r.Method != http.MethodGet && r.Method != http.MethodHead {
		http.Error(w, "Method Not Allowed", http.StatusMethodNotAllowed)
		return false
	}
	provided := strings.TrimSpace(r.Header.Get("X-Playtest-Token"))
	if !s.hasValidToken(provided) {
		http.Error(w, "Forbidden: invalid wasm token", http.StatusForbidden)
		return false
	}
	return true
}

func (s *Service) handleRunnerHTML(w http.ResponseWriter, r *http.Request) {
	if !s.authorizeRunnerRequest(w, r) {
		return
	}

	q := r.URL.Query()
	buildID := strings.TrimSpace(q.Get("buildId"))
	demoParam := strings.TrimSpace(strings.ToLower(q.Get("demo")))
	demoMode := demoParam == "1" || demoParam == "true"

	runnerID, err := strconv.Atoi(strings.TrimSpace(q.Get("runnerId")))
	if err != nil || runnerID < 1 {
		runnerID = 1
	}

	mutedParam := strings.TrimSpace(strings.ToLower(q.Get("muted")))
	initialMuted := mutedParam == "1" || mutedParam == "true"

	captureIntervalMs, err := strconv.Atoi(strings.TrimSpace(q.Get("captureIntervalMs")))
	if err != nil || captureIntervalMs < 1 {
		captureIntervalMs = 16
	}

	dvrDurationSec := DefaultDvrDurationSec
	if rawDvr := strings.TrimSpace(q.Get("dvrDurationSec")); rawDvr != "" {
		if parsed, parseErr := strconv.Atoi(rawDvr); parseErr == nil {
			dvrDurationSec = ClampDvrDurationSec(parsed)
		}
	}

	var wasmExecInline string
	var wasmBinaryURL string
	var wasmToken string
	if !demoMode {
		if buildID == "" {
			http.Error(w, "Missing buildId query parameter", http.StatusBadRequest)
			return
		}
		if _, err := s.resolveCompiledWasm(buildID); err != nil {
			http.Error(w, err.Error(), http.StatusNotFound)
			return
		}
		wasmExecPath, err := ResolveWasmExecJsPath(r.Context())
		if err != nil {
			http.Error(w, err.Error(), http.StatusInternalServerError)
			return
		}
		rawExec, err := os.ReadFile(wasmExecPath)
		if err != nil {
			http.Error(w, fmt.Sprintf("Failed to read wasm_exec.js: %v", err), http.StatusInternalServerError)
			return
		}
		wasmExecInline = strings.ReplaceAll(string(rawExec), "</script", `<\/script`)
		wasmExecInline = strings.ReplaceAll(wasmExecInline, "</SCRIPT", `<\/SCRIPT`)
		wasmBinaryURL = fmt.Sprintf("/playtest/wasm?buildId=%s", url.QueryEscape(buildID))
		wasmToken = s.token
	}

	htmlDoc, err := buildRunnerHTML(runnerHTMLParams{
		runnerID:          runnerID,
		demoMode:          demoMode,
		initialMuted:      initialMuted,
		captureIntervalMs: captureIntervalMs,
		dvrDurationSec:    dvrDurationSec,
		wasmBinaryURL:     wasmBinaryURL,
		wasmToken:         wasmToken,
		wasmExecInline:    wasmExecInline,
	})
	if err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}

	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("Content-Security-Policy", runnerCSPHeader)
	w.WriteHeader(http.StatusOK)
	_, _ = w.Write([]byte(htmlDoc))
}

func (s *Service) handleWasmBinary(w http.ResponseWriter, r *http.Request) {
	if !s.authorizeWasmRequest(w, r) {
		return
	}
	buildID := strings.TrimSpace(r.URL.Query().Get("buildId"))
	rec, err := s.resolveCompiledWasm(buildID)
	if err != nil {
		status := http.StatusNotFound
		if strings.Contains(err.Error(), "invalid buildId") {
			status = http.StatusBadRequest
		}
		http.Error(w, err.Error(), status)
		return
	}
	w.Header().Set("Content-Type", "application/wasm")
	w.Header().Set("Cache-Control", "no-store")
	http.ServeFile(w, r, rec.wasmPath)
}

type runnerHTMLParams struct {
	runnerID          int
	demoMode          bool
	initialMuted      bool
	captureIntervalMs int
	dvrDurationSec    int
	wasmBinaryURL     string
	wasmToken         string
	wasmExecInline    string
}

func buildRunnerHTML(p runnerHTMLParams) (string, error) {
	tmpl, err := RunnerHTMLTemplate()
	if err != nil {
		return "", err
	}
	if !strings.Contains(tmpl, runnerCfgPlaceholder) || !strings.Contains(tmpl, runnerWasmExecPlaceholder) {
		return "", fmt.Errorf("embedded runner.html is missing required bootstrap placeholders")
	}

	cfgJSON, err := json.Marshal(struct {
		RunnerID          int    `json:"runnerId"`
		DemoMode          bool   `json:"demoMode"`
		WasmBinaryURL     string `json:"wasmBinaryUrl"`
		WasmToken         string `json:"wasmToken,omitempty"`
		CaptureIntervalMs int    `json:"captureIntervalMs"`
		DvrDurationSec    int    `json:"dvrDurationSec"`
		InitialMuted      bool   `json:"initialMuted"`
	}{
		RunnerID:          p.runnerID,
		DemoMode:          p.demoMode,
		WasmBinaryURL:     p.wasmBinaryURL,
		WasmToken:         p.wasmToken,
		CaptureIntervalMs: p.captureIntervalMs,
		DvrDurationSec:    ClampDvrDurationSec(p.dvrDurationSec),
		InitialMuted:      p.initialMuted,
	})
	if err != nil {
		return "", fmt.Errorf("marshal runner config: %w", err)
	}

	safeCfgJSON := strings.ReplaceAll(string(cfgJSON), "</", `<\/`)
	wasmExecTag := ""
	if p.wasmExecInline != "" {
		wasmExecTag = "<script>\n" + p.wasmExecInline + "\n</script>"
	}

	out := strings.Replace(tmpl, runnerCfgPlaceholder, safeCfgJSON, 1)
	out = strings.Replace(out, runnerWasmExecPlaceholder, wasmExecTag, 1)
	return out, nil
}
