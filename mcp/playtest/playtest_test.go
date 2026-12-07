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
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestWorkspaceAndPackageDiscovery(t *testing.T) {
	tmp := t.TempDir()
	ws := filepath.Join(tmp, "mygame")
	cmdGame := filepath.Join(ws, "cmd", "game")
	if err := os.MkdirAll(cmdGame, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(ws, "go.mod"), []byte("module example.com/mygame\n\ngo 1.26\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(cmdGame, "main.go"), []byte("package main\nfunc main() {}\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	norm, err := NormalizeWorkspacePath("file://" + ws)
	if err != nil {
		t.Fatalf("NormalizeWorkspacePath(file://): %v", err)
	}
	if norm != filepath.Clean(ws) {
		t.Fatalf("expected %q, got %q", ws, norm)
	}

	pkg, err := DiscoverMainPackage(ws, "")
	if err != nil {
		t.Fatalf("DiscoverMainPackage failed: %v", err)
	}
	if pkg != "./cmd/game" {
		t.Fatalf("expected ./cmd/game, got %q", pkg)
	}

	// Traversal & absolute package rejection
	for _, bad := range []string{"../escape", "/etc", "cmd/../../etc"} {
		if _, err := DiscoverMainPackage(ws, bad); err == nil {
			t.Fatalf("expected error for bad package %q", bad)
		}
	}

	// Symlink escape rejection
	outside := filepath.Join(tmp, "outside")
	if err := os.MkdirAll(outside, 0o755); err != nil {
		t.Fatal(err)
	}
	linkPath := filepath.Join(ws, "evil-link")
	if err := os.Symlink(outside, linkPath); err == nil {
		if _, err := DiscoverMainPackage(ws, "evil-link"); err == nil {
			t.Fatalf("expected symlink escape error for evil-link")
		}
	}
}

func TestStateAndCapturesAndHTTPBridge(t *testing.T) {
	dataDir := filepath.Join(t.TempDir(), "data")
	svc, err := NewService(Config{
		DataDir:      dataDir,
		BuildTimeout: 30 * time.Second,
	})
	if err != nil {
		t.Fatalf("NewService failed: %v", err)
	}
	defer func() { _ = svc.Close() }()

	if !strings.HasPrefix(svc.Origin(), "http://127.0.0.1:") {
		t.Fatalf("expected loopback origin, got %q", svc.Origin())
	}

	// Preferences persistence & DVR duration clamping roundtrip
	if got := svc.GetState().DvrDurationSec; got != DefaultDvrDurationSec {
		t.Fatalf("expected default DvrDurationSec=%d, got %d", DefaultDvrDurationSec, got)
	}
	if ClampDvrDurationSec(0) != DefaultDvrDurationSec ||
		ClampDvrDurationSec(-5) != DefaultDvrDurationSec ||
		ClampDvrDurationSec(2) != MinDvrDurationSec ||
		ClampDvrDurationSec(300) != MaxDvrDurationSec ||
		ClampDvrDurationSec(60) != 60 {
		t.Fatalf("ClampDvrDurationSec returned unexpected values")
	}

	ws := t.TempDir()
	pkg := "./cmd/hero"
	muted := true
	dvrSec := 60
	theme := "light"
	st, err := svc.UpdatePreferences(&ws, &pkg, &muted, &dvrSec, &theme)
	if err != nil {
		t.Fatalf("UpdatePreferences failed: %v", err)
	}
	if st.LastWorkspace != ws || st.LastPkg != pkg || !st.Muted || st.DvrDurationSec != 60 || st.Theme != "light" {
		t.Fatalf("unexpected persisted state: %+v", st)
	}

	// Reload from disk to verify dvrDurationSec and theme persistence
	reloadedStore, err := newStateStore(dataDir)
	if err != nil {
		t.Fatalf("newStateStore reload failed: %v", err)
	}
	if reloadedStore.Get().DvrDurationSec != 60 || reloadedStore.Get().Theme != "light" {
		t.Fatalf("expected persisted DvrDurationSec=60 and Theme=light after reload, got %+v", reloadedStore.Get())
	}

	// Verify clamping in UpdatePreferences (<5 -> 5, >120 -> 120, 0 -> 30, invalid theme -> host)
	tooLow := 2
	badTheme := "neon"
	if stLow, err := svc.UpdatePreferences(nil, nil, nil, &tooLow, &badTheme); err != nil || stLow.DvrDurationSec != MinDvrDurationSec || stLow.Theme != DefaultTheme {
		t.Fatalf("expected clamped low DvrDurationSec=%d and Theme=%q, got %+v (err=%v)", MinDvrDurationSec, DefaultTheme, stLow, err)
	}
	tooHigh := 240
	if stHigh, err := svc.UpdatePreferences(nil, nil, nil, &tooHigh, nil); err != nil || stHigh.DvrDurationSec != MaxDvrDurationSec {
		t.Fatalf("expected clamped high DvrDurationSec=%d, got %+v (err=%v)", MaxDvrDurationSec, stHigh, err)
	}
	zeroSec := 0
	if stZero, err := svc.UpdatePreferences(nil, nil, nil, &zeroSec, nil); err != nil || stZero.DvrDurationSec != DefaultDvrDurationSec {
		t.Fatalf("expected zero DvrDurationSec to normalize to %d, got %+v (err=%v)", DefaultDvrDurationSec, stZero, err)
	}

	// Verify Go toolchain inspection reports WASM readiness in test environment
	goVer, wasmReady := InspectGoToolchain(context.Background())
	if !wasmReady || goVer == "" {
		t.Fatalf("expected wasmReady=true and non-empty goVer in Go test environment, got (%q, %v)", goVer, wasmReady)
	}

	// Save & read capture
	pngStub := []byte("\x89PNG\r\n\x1a\nstub")
	saved, err := svc.SaveCaptureBytes("bug_frame_1.png", "image/png", pngStub)
	if err != nil {
		t.Fatalf("SaveCaptureBytes failed: %v", err)
	}
	if !strings.HasPrefix(saved.ResourceURI, "playtest://captures/") {
		t.Fatalf("unexpected resourceUri: %q", saved.ResourceURI)
	}
	readBytes, mimeType, err := svc.ReadCapture(saved.CaptureID, saved.Filename)
	if err != nil {
		t.Fatalf("ReadCapture failed: %v", err)
	}
	if mimeType != "image/png" || string(readBytes) != string(pngStub) {
		t.Fatalf("ReadCapture mismatch: mime=%q len=%d", mimeType, len(readBytes))
	}

	// Reject bad capture filenames
	if _, err := svc.SaveCaptureBytes("../bad.png", "image/png", pngStub); err == nil {
		t.Fatalf("expected error for traversal capture filename")
	}

	// HTTP security & CSP headers on runner endpoint
	handler := svc.httpHandler()
	reqBad := httptest.NewRequest(http.MethodGet, "/playtest/runner?demo=1&token=wrong", nil)
	recBad := httptest.NewRecorder()
	handler.ServeHTTP(recBad, reqBad)
	if recBad.Code != http.StatusForbidden {
		t.Fatalf("expected 403 on bad token, got %d", recBad.Code)
	}

	reqOK := httptest.NewRequest(http.MethodGet, "/playtest/runner?demo=1&dvrDurationSec=60&token="+svc.Token(), nil)
	recOK := httptest.NewRecorder()
	handler.ServeHTTP(recOK, reqOK)
	if recOK.Code != http.StatusOK {
		t.Fatalf("expected 200 on demo runner, got %d (%s)", recOK.Code, recOK.Body.String())
	}
	csp := recOK.Header().Get("Content-Security-Policy")
	if !strings.Contains(csp, "'wasm-unsafe-eval'") || strings.Contains(strings.ToLower(csp), "frame-ancestors") {
		t.Fatalf("unexpected runner CSP header: %q", csp)
	}
	body := recOK.Body.String()
	if !strings.Contains(body, `id="playtest-runner-config"`) || !strings.Contains(body, "DVR_SYNC") || !strings.Contains(body, "createImageBitmap") {
		t.Fatalf("expected typed runner bootstrap config and cross-origin ImageBitmap DVR_SYNC bridge in runner HTML")
	}
	if !strings.Contains(body, "VideoEncoder") || !strings.Contains(body, "X-Playtest-Token") || !strings.Contains(body, `"dvrDurationSec":60`) {
		t.Fatalf("expected live 60 FPS hardware VideoEncoder DVR, X-Playtest-Token auth, and dvrDurationSec=60 in runner HTML")
	}
	if strings.Contains(body, "const maxW = 640") || strings.Contains(body, "convertToBlob") {
		t.Fatalf("runner HTML must not contain legacy 640px downscale or CPU WebP convertToBlob DVR loop")
	}

	// Compile real minimal Go WASM package (not Ebitengine, pure stdlib)
	gameDir := filepath.Join(t.TempDir(), "wasm_game")
	if err := os.MkdirAll(gameDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(gameDir, "go.mod"), []byte("module example.com/wasm_game\n\ngo 1.26\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(gameDir, "main.go"), []byte("package main\nimport \"fmt\"\nfunc main() { fmt.Println(\"hi wasm\") }\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	buildRes, err := svc.CompileGoWasm(context.Background(), gameDir, ".")
	if err != nil {
		t.Fatalf("CompileGoWasm failed: %v", err)
	}
	if !buildRes.OK || buildRes.WasmBytes <= 0 || !strings.HasPrefix(buildRes.RunnerURL, svc.Origin()) {
		t.Fatalf("unexpected build result: %+v", buildRes)
	}

	// End-to-end non-demo WASM runner check: verify /playtest/runner injects wasmToken + wasmBinaryUrl
	// and that those exact values authorize GET /playtest/wasm with X-Playtest-Token.
	reqRealRunner := httptest.NewRequest(http.MethodGet, "/playtest/runner?buildId="+buildRes.BuildID+"&token="+svc.Token(), nil)
	recRealRunner := httptest.NewRecorder()
	handler.ServeHTTP(recRealRunner, reqRealRunner)
	if recRealRunner.Code != http.StatusOK {
		t.Fatalf("expected 200 on non-demo /playtest/runner, got %d (%s)", recRealRunner.Code, recRealRunner.Body.String())
	}
	realBody := recRealRunner.Body.String()
	const cfgStartTag = `<script id="playtest-runner-config" type="application/json">`
	startIdx := strings.Index(realBody, cfgStartTag)
	if startIdx < 0 {
		t.Fatalf("non-demo runner HTML missing #playtest-runner-config script tag")
	}
	afterStart := realBody[startIdx+len(cfgStartTag):]
	endIdx := strings.Index(afterStart, "</script>")
	if endIdx < 0 {
		t.Fatalf("non-demo runner HTML missing closing </script> for #playtest-runner-config")
	}
	var parsedCfg struct {
		DemoMode      bool   `json:"demoMode"`
		WasmBinaryURL string `json:"wasmBinaryUrl"`
		WasmToken     string `json:"wasmToken"`
	}
	if err := json.Unmarshal([]byte(afterStart[:endIdx]), &parsedCfg); err != nil {
		t.Fatalf("unmarshal runner bootstrap config JSON: %v", err)
	}
	if parsedCfg.DemoMode || parsedCfg.WasmBinaryURL != "/playtest/wasm?buildId="+buildRes.BuildID || parsedCfg.WasmToken != svc.Token() {
		t.Fatalf("non-demo runner bootstrap config missing wasmBinaryUrl or wasmToken: %+v", parsedCfg)
	}
	if !strings.Contains(realBody, "globalThis.Go") && !strings.Contains(realBody, "window.Go") {
		t.Fatalf("expected inlined wasm_exec.js runtime in non-demo runner HTML")
	}

	reqWasmNoTok := httptest.NewRequest(http.MethodGet, parsedCfg.WasmBinaryURL, nil)
	recWasmNoTok := httptest.NewRecorder()
	handler.ServeHTTP(recWasmNoTok, reqWasmNoTok)
	if recWasmNoTok.Code != http.StatusForbidden {
		t.Fatalf("expected 403 on /playtest/wasm without X-Playtest-Token header, got %d", recWasmNoTok.Code)
	}

	reqWasm := httptest.NewRequest(http.MethodGet, parsedCfg.WasmBinaryURL, nil)
	reqWasm.Header.Set("X-Playtest-Token", parsedCfg.WasmToken)
	recWasm := httptest.NewRecorder()
	handler.ServeHTTP(recWasm, reqWasm)
	if recWasm.Code != http.StatusOK || recWasm.Header().Get("Content-Type") != "application/wasm" {
		t.Fatalf("unexpected /playtest/wasm response: code=%d ct=%q", recWasm.Code, recWasm.Header().Get("Content-Type"))
	}
	if recWasm.Body.Len() < 4 || string(recWasm.Body.Bytes()[:4]) != "\x00asm" {
		t.Fatalf("expected valid WASM magic header from /playtest/wasm, got %d bytes", recWasm.Body.Len())
	}

	// Verify removed /playtest/wasm_exec.js endpoint returns 404
	reqLegacyExec := httptest.NewRequest(http.MethodGet, "/playtest/wasm_exec.js?token="+svc.Token(), nil)
	recLegacyExec := httptest.NewRecorder()
	handler.ServeHTTP(recLegacyExec, reqLegacyExec)
	if recLegacyExec.Code != http.StatusNotFound {
		t.Fatalf("expected 404 on removed /playtest/wasm_exec.js endpoint, got %d", recLegacyExec.Code)
	}

	// Verify HTTP binary capture upload endpoint supports CORS preflight, X-Playtest-Token header auth, and raw MP4 POST
	reqPreflight := httptest.NewRequest(http.MethodOptions, "/playtest/captures", nil)
	recPreflight := httptest.NewRecorder()
	handler.ServeHTTP(recPreflight, reqPreflight)
	if recPreflight.Code != http.StatusNoContent ||
		recPreflight.Header().Get("Access-Control-Allow-Origin") != "*" ||
		!strings.Contains(recPreflight.Header().Get("Access-Control-Allow-Headers"), "X-Playtest-Token") {
		t.Fatalf("unexpected OPTIONS /playtest/captures response: code=%d headers=%+v", recPreflight.Code, recPreflight.Header())
	}

	// Query-string-only token must be rejected on /playtest/captures (header auth required)
	reqUploadQueryOnly := httptest.NewRequest(http.MethodPost, "/playtest/captures?filename=clip.mp4&token="+svc.Token(), strings.NewReader("bad"))
	recUploadQueryOnly := httptest.NewRecorder()
	handler.ServeHTTP(recUploadQueryOnly, reqUploadQueryOnly)
	if recUploadQueryOnly.Code != http.StatusForbidden {
		t.Fatalf("expected 403 on query-only capture upload token, got %d", recUploadQueryOnly.Code)
	}

	reqUploadBadTok := httptest.NewRequest(http.MethodPost, "/playtest/captures?filename=clip.mp4", strings.NewReader("bad"))
	reqUploadBadTok.Header.Set("X-Playtest-Token", "wrong")
	recUploadBadTok := httptest.NewRecorder()
	handler.ServeHTTP(recUploadBadTok, reqUploadBadTok)
	if recUploadBadTok.Code != http.StatusForbidden {
		t.Fatalf("expected 403 on bad capture upload token, got %d", recUploadBadTok.Code)
	}

	mp4HttpStub := []byte("\x00\x00\x00\x18ftypisom\x00\x00\x02\x00isomavc1")
	reqUpload := httptest.NewRequest(
		http.MethodPost,
		"/playtest/captures?filename=http-clip.mp4",
		strings.NewReader(string(mp4HttpStub)),
	)
	reqUpload.Header.Set("Content-Type", "video/mp4")
	reqUpload.Header.Set("X-Playtest-Token", svc.Token())
	recUpload := httptest.NewRecorder()
	handler.ServeHTTP(recUpload, reqUpload)
	if recUpload.Code != http.StatusOK || recUpload.Header().Get("Access-Control-Allow-Origin") != "*" {
		t.Fatalf("expected 200 + CORS on POST /playtest/captures, got %d (%s)", recUpload.Code, recUpload.Body.String())
	}
	var uploadOut SaveCaptureOutput
	if err := json.Unmarshal(recUpload.Body.Bytes(), &uploadOut); err != nil {
		t.Fatalf("unmarshal upload response: %v", err)
	}
	if uploadOut.MimeType != "video/mp4" || !strings.HasPrefix(uploadOut.ResourceURI, "playtest://captures/") || uploadOut.BytesWritten != len(mp4HttpStub) {
		t.Fatalf("unexpected uploadOut: %+v", uploadOut)
	}
	readBack, readBackMime, err := svc.ReadCapture(uploadOut.CaptureID, uploadOut.Filename)
	if err != nil || readBackMime != "video/mp4" || string(readBack) != string(mp4HttpStub) {
		t.Fatalf("ReadCapture after HTTP upload failed: err=%v mime=%q", err, readBackMime)
	}
}

func TestFsDefaultsAndMp4Capture(t *testing.T) {
	fakeHome := t.TempDir()
	t.Setenv("HOME", fakeHome)

	safeProjectsDir := filepath.Join(fakeHome, "projects")
	if err := os.MkdirAll(safeProjectsDir, 0o755); err != nil {
		t.Fatal(err)
	}
	for _, secretDir := range []string{".ssh", ".gnupg", ".aws", ".kube", ".docker", filepath.Join(".config", "gcloud")} {
		if err := os.MkdirAll(filepath.Join(fakeHome, secretDir), 0o700); err != nil {
			t.Fatal(err)
		}
	}

	projectDir := t.TempDir()
	dataDir := filepath.Join(t.TempDir(), "data")

	svc, err := NewService(Config{
		DataDir: dataDir,
	})
	if err != nil {
		t.Fatalf("NewService failed: %v", err)
	}
	defer func() { _ = svc.Close() }()

	if svc.CaptureUploadURL() != svc.Origin()+"/playtest/captures" || strings.Contains(svc.CaptureUploadURL(), "token=") {
		t.Fatalf("expected token-free CaptureUploadURL, got %q", svc.CaptureUploadURL())
	}

	// Hardened FS jail: bare $HOME, system paths, and sensitive dot-directories must be rejected
	for _, blocked := range []string{
		fakeHome,
		"~",
		filepath.Join(fakeHome, ".ssh"),
		"~/.ssh",
		filepath.Join(fakeHome, ".gnupg"),
		filepath.Join(fakeHome, ".aws"),
		filepath.Join(fakeHome, ".kube"),
		filepath.Join(fakeHome, ".docker"),
		filepath.Join(fakeHome, ".config", "gcloud"),
		"/etc",
	} {
		if _, err := svc.ListDir(blocked); err == nil {
			t.Fatalf("expected FS jail to block ListDir(%q), but it succeeded", blocked)
		}
	}

	// Before any workspace is persisted, GetFsInfo defaults to a safe non-$HOME subfolder (e.g. ~/projects)
	initialInfo := svc.GetFsInfo("")
	if initialInfo.DefaultDir != safeProjectsDir || initialInfo.WorkspaceDir != "" || initialInfo.HomeDir != "" {
		t.Fatalf("expected initial DefaultDir=%q WorkspaceDir=\"\" HomeDir=\"\", got %+v", safeProjectsDir, initialInfo)
	}
	// ParentDir of ~/projects must be nil so "Up" cannot climb into bare $HOME
	projectsListed, err := svc.ListDir(safeProjectsDir)
	if err != nil {
		t.Fatalf("ListDir(%q) failed: %v", safeProjectsDir, err)
	}
	if projectsListed.ParentDir != nil {
		t.Fatalf("expected nil ParentDir for %q so user cannot traverse into bare $HOME, got %q", safeProjectsDir, *projectsListed.ParentDir)
	}

	// Persist a real project directory
	pkg := "."
	if _, err := svc.UpdatePreferences(&projectDir, &pkg, nil, nil, nil); err != nil {
		t.Fatalf("UpdatePreferences failed: %v", err)
	}

	// Default directory starts at active/last project workspace
	fsInfo := svc.GetFsInfo("")
	if fsInfo.DefaultDir != projectDir || fsInfo.WorkspaceDir != projectDir {
		t.Fatalf("expected DefaultDir=%q WorkspaceDir=%q, got DefaultDir=%q WorkspaceDir=%q", projectDir, projectDir, fsInfo.DefaultDir, fsInfo.WorkspaceDir)
	}

	// If LastWorkspace points to a missing directory, fall back to safeProjectsDir (never bare $HOME)
	missingDir := filepath.Join(t.TempDir(), "does-not-exist")
	if _, err := svc.UpdatePreferences(&missingDir, &pkg, nil, nil, nil); err != nil {
		t.Fatalf("UpdatePreferences(missingDir) failed: %v", err)
	}
	fsMissing := svc.GetFsInfo("")
	if fsMissing.DefaultDir != safeProjectsDir || fsMissing.WorkspaceDir != "" {
		t.Fatalf("expected missing workspace to fall back to %q, got DefaultDir=%q WorkspaceDir=%q", safeProjectsDir, fsMissing.DefaultDir, fsMissing.WorkspaceDir)
	}

	// ListDir returns subdirectories and package defaults without legacy filter/files fields
	listed, err := svc.ListDir(projectDir)
	if err != nil {
		t.Fatalf("ListDir(%q) failed: %v", projectDir, err)
	}
	if listed.DefaultPkg != "." || len(listed.Packages) == 0 {
		t.Fatalf("unexpected ListDir result: %+v", listed)
	}

	// Antigravity git worktrees and arbitrary project folders under $HOME work without hardcoded allowlist blocks
	worktreeDir := filepath.Join(fakeHome, ".gemini", "antigravity", "worktrees", "chibiten", "add_sega_cd_support")
	if err := os.MkdirAll(worktreeDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(worktreeDir, "go.mod"), []byte("module example.com/chibiten\n\ngo 1.26\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(worktreeDir, "main.go"), []byte("package main\nfunc main() {}\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	wtListed, err := svc.ListDir(worktreeDir)
	if err != nil {
		t.Fatalf("expected ListDir on Antigravity worktree %q to succeed, got: %v", worktreeDir, err)
	}
	if !wtListed.HasGoMod || wtListed.DefaultPkg != "." {
		t.Fatalf("unexpected worktree ListDir result: %+v", wtListed)
	}
	wtResolved, err := svc.ResolveWorkspace(worktreeDir, "")
	if err != nil {
		t.Fatalf("expected ResolveWorkspace on Antigravity worktree %q to succeed, got: %v", worktreeDir, err)
	}
	if !wtResolved.HasGoMod || wtResolved.Pkg != "." {
		t.Fatalf("unexpected worktree ResolveWorkspace result: %+v", wtResolved)
	}

	// SaveCaptureBytes stages video/mp4 captures and serves them via ReadCapture
	mp4Stub := []byte{
		0x00, 0x00, 0x00, 0x18, 'f', 't', 'y', 'p',
		'i', 's', 'o', 'm', 0x00, 0x00, 0x02, 0x00,
		'i', 's', 'o', 'm', 'a', 'v', 'c', '1',
	}

	chatMp4, err := svc.SaveCaptureBytes("dvr-clip-1.mp4", "video/mp4", mp4Stub)
	if err != nil {
		t.Fatalf("SaveCaptureBytes(mp4) failed: %v", err)
	}
	if chatMp4.MimeType != "video/mp4" || !strings.HasPrefix(chatMp4.ResourceURI, "playtest://captures/") {
		t.Fatalf("unexpected mp4 capture output: %+v", chatMp4)
	}
	readMp4, readMp4Mime, err := svc.ReadCapture(chatMp4.CaptureID, chatMp4.Filename)
	if err != nil || readMp4Mime != "video/mp4" || string(readMp4) != string(mp4Stub) {
		t.Fatalf("ReadCapture(mp4) mismatch: err=%v mime=%q len=%d", err, readMp4Mime, len(readMp4))
	}
}

func TestMCPConfigPersistenceReloadAndPermissions(t *testing.T) {
	dataDir := filepath.Join(t.TempDir(), "mcp-cfg-data")
	svc, err := NewService(Config{
		DataDir:      dataDir,
		BuildTimeout: 30 * time.Second,
	})
	if err != nil {
		t.Fatalf("NewService failed: %v", err)
	}
	defer func() { _ = svc.Close() }()

	mode := "vertex"
	proj := "my-studio-proj"
	loc := "us-central1"
	key := "secret-token-xyz"
	st, err := svc.UpdateMCPConfig(MCPConfigUpdate{
		AuthMode:            &mode,
		GoogleCloudProject:  &proj,
		GoogleCloudLocation: &loc,
		GeminiAPIKey:        &key,
	})
	if err != nil {
		t.Fatalf("UpdateMCPConfig failed: %v", err)
	}
	if st.MCPConfig.AuthMode != "vertex" || st.MCPConfig.GoogleCloudProject != proj || st.MCPConfig.GoogleCloudLocation != loc || st.MCPConfig.GeminiAPIKey != key {
		t.Fatalf("unexpected saved MCPConfig: %+v", st.MCPConfig)
	}

	view := st.Sanitized()
	if !view.MCPConfig.HasGeminiAPIKey || view.MCPConfig.GoogleCloudProject != proj || view.MCPConfig.GoogleCloudLocation != loc {
		t.Fatalf("unexpected Sanitized view: %+v", view)
	}
	rawView, _ := json.Marshal(view)
	if strings.Contains(string(rawView), key) {
		t.Fatalf("Sanitized view must never contain raw API key: %s", string(rawView))
	}

	// Verify 0600 permissions on playtest-state.json
	statePath := filepath.Join(dataDir, "playtest-state.json")
	info, err := os.Stat(statePath)
	if err != nil {
		t.Fatalf("stat playtest-state.json: %v", err)
	}
	if perms := info.Mode().Perm(); perms != 0o600 {
		t.Fatalf("expected playtest-state.json mode 0600, got %04o", perms)
	}

	// Verify ReloadState picks up on-disk edits
	rawFile, err := os.ReadFile(statePath)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(statePath, []byte(strings.Replace(string(rawFile), "us-central1", "asia-northeast1", 1)), 0o600); err != nil {
		t.Fatal(err)
	}
	reloaded, err := svc.ReloadState()
	if err != nil {
		t.Fatalf("ReloadState failed: %v", err)
	}
	if reloaded.MCPConfig.GoogleCloudLocation != "asia-northeast1" {
		t.Fatalf("expected ReloadState location asia-northeast1, got %q", reloaded.MCPConfig.GoogleCloudLocation)
	}

	// Verify ReloadState fails fast on corrupt JSON
	if err := os.WriteFile(statePath, []byte("{corrupt"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := svc.ReloadState(); err == nil {
		t.Fatalf("expected ReloadState to fail fast on corrupt JSON")
	}
}
