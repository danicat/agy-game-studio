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

package main

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"image"
	"image/color"
	"image/png"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/danicat/agy-game-studio/mcp/playtest"
	"github.com/modelcontextprotocol/go-sdk/mcp"
)

func connectInMemoryMCP(t *testing.T) (*mcp.ClientSession, *playtest.Service) {
	t.Helper()
	ctx := context.Background()
	svc, err := playtest.NewService(playtest.Config{
		DataDir: t.TempDir(),
	})
	if err != nil {
		t.Fatalf("playtest.NewService failed: %v", err)
	}
	t.Cleanup(func() {
		_ = svc.Close()
	})

	server := NewServer(svc)
	client := mcp.NewClient(&mcp.Implementation{Name: "test-client", Version: "0.1.0"}, nil)

	serverTransport, clientTransport := mcp.NewInMemoryTransports()
	if _, err := server.Connect(ctx, serverTransport, nil); err != nil {
		t.Fatalf("server.Connect failed: %v", err)
	}
	session, err := client.Connect(ctx, clientTransport, nil)
	if err != nil {
		t.Fatalf("client.Connect failed: %v", err)
	}
	t.Cleanup(func() {
		_ = session.Close()
	})
	return session, svc
}

func decodeStructured[T any](t *testing.T, res *mcp.CallToolResult) T {
	t.Helper()
	if res.IsError {
		t.Fatalf("tool returned IsError=true: %+v", res.Content)
	}
	raw, err := json.Marshal(res.StructuredContent)
	if err != nil {
		t.Fatalf("marshal structuredContent: %v", err)
	}
	var out T
	if err := json.Unmarshal(raw, &out); err != nil {
		t.Fatalf("unmarshal structuredContent: %v (raw=%s)", err, string(raw))
	}
	return out
}

func callToolErrorText(t *testing.T, res *mcp.CallToolResult) string {
	t.Helper()
	if !res.IsError {
		t.Fatalf("expected IsError=true, got IsError=false (structured=%+v)", res.StructuredContent)
	}
	var parts []string
	for _, c := range res.Content {
		if tc, ok := c.(*mcp.TextContent); ok {
			parts = append(parts, tc.Text)
		}
	}
	return strings.Join(parts, "\n")
}

func makeMinimalPNG(t *testing.T, w, h int) []byte {
	t.Helper()
	img := image.NewRGBA(image.Rect(0, 0, w, h))
	img.Set(0, 0, color.RGBA{R: 0, G: 255, B: 0, A: 255})
	var buf bytes.Buffer
	if err := png.Encode(&buf, img); err != nil {
		t.Fatalf("png.Encode failed: %v", err)
	}
	return buf.Bytes()
}

func TestMCPServerDiscoveryAndTools(t *testing.T) {
	ctx := context.Background()
	session, _ := connectInMemoryMCP(t)

	if initRes := session.InitializeResult(); initRes == nil || initRes.ServerInfo == nil || initRes.ServerInfo.Version != version || version == "" {
		t.Fatalf("expected server version %q, got %+v", version, initRes)
	}
	if initRes := session.InitializeResult(); initRes.Capabilities == nil || initRes.Capabilities.Resources == nil {
		t.Fatalf("expected server Resources capability to be advertised, got %+v", initRes.Capabilities)
	}

	// 1. Verify all 6 model-only asset tools + 6 Playtest MCP App tools are registered
	toolsRes, err := session.ListTools(ctx, nil)
	if err != nil {
		t.Fatalf("ListTools failed: %v", err)
	}
	byName := make(map[string]*mcp.Tool, len(toolsRes.Tools))
	for _, tool := range toolsRes.Tools {
		byName[tool.Name] = tool
	}
	modelOnlyTools := []string{
		"music_synthesize",
		"sfx_synthesize",
		"sprite_compile",
		"sprite_normalize",
		"image_generate",
		"music_generate",
	}
	appOnlyTools := []string{
		"playtest_get_state",
		"playtest_build",
		"playtest_set_preferences",
		"playtest_reload_mcp",
		"playtest_fs_info",
		"playtest_fs_list",
	}
	wantTools := append(append([]string{}, modelOnlyTools...), "open_playtest")
	wantTools = append(wantTools, appOnlyTools...)
	if len(byName) != len(wantTools) {
		t.Fatalf("expected %d registered tools, got %d (%+v)", len(wantTools), len(byName), byName)
	}
	for _, name := range wantTools {
		tool, ok := byName[name]
		if !ok {
			t.Fatalf("missing expected MCP tool %q in %+v", name, byName)
		}
		if tool.InputSchema == nil {
			t.Fatalf("tool %q missing InputSchema", name)
		}
	}
	for _, name := range modelOnlyTools {
		metaBytes, err := json.Marshal(byName[name].Meta)
		if err != nil {
			t.Fatalf("marshal %s meta: %v", name, err)
		}
		if !strings.Contains(string(metaBytes), `"visibility":["model"]`) {
			t.Fatalf("tool %q must explicitly set _meta.ui.visibility=[\"model\"], got %s", name, string(metaBytes))
		}
	}
	for _, name := range appOnlyTools {
		metaBytes, err := json.Marshal(byName[name].Meta)
		if err != nil {
			t.Fatalf("marshal %s meta: %v", name, err)
		}
		if !strings.Contains(string(metaBytes), `"visibility":["app"]`) {
			t.Fatalf("tool %q must explicitly set _meta.ui.visibility=[\"app\"], got %s", name, string(metaBytes))
		}
	}

	for _, mediaTool := range []string{"image_generate", "music_generate"} {
		tool := byName[mediaTool]
		schemaMap, ok := tool.InputSchema.(map[string]any)
		if !ok {
			t.Fatalf("%s InputSchema is not a map: %T", mediaTool, tool.InputSchema)
		}
		reqRaw, _ := schemaMap["required"].([]any)
		var reqFields []string
		for _, r := range reqRaw {
			if s, ok := r.(string); ok {
				reqFields = append(reqFields, s)
			}
		}
		if !slices.Contains(reqFields, "prompt") || !slices.Contains(reqFields, "outPath") || len(reqFields) != 2 {
			t.Fatalf("%s unexpected required fields: %v", mediaTool, reqFields)
		}
		if props, ok := schemaMap["properties"].(map[string]any); ok {
			if _, hasProj := props["project"]; hasProj {
				t.Fatalf("%s must not expose LLM-writable 'project' property", mediaTool)
			}
			if _, hasLoc := props["location"]; hasLoc {
				t.Fatalf("%s must not expose LLM-writable 'location' property", mediaTool)
			}
		}
		if tool.OutputSchema == nil {
			t.Fatalf("%s missing OutputSchema", mediaTool)
		}
	}

	tmpDir := t.TempDir()

	// 2. sfx_synthesize (valid + invalid syntax returning IsError=true)
	sfxWav := filepath.Join(tmpDir, "laser.wav")
	sfxRes, err := session.CallTool(ctx, &mcp.CallToolParams{
		Name: "sfx_synthesize",
		Arguments: map[string]any{
			"filePath":   filepath.Join("..", "tests", "fixtures", "sfx", "laser_arcade.sfx"),
			"outWavPath": sfxWav,
		},
	})
	if err != nil {
		t.Fatalf("sfx_synthesize CallTool failed: %v", err)
	}
	if _, statErr := os.Stat(sfxWav); statErr != nil {
		t.Fatalf("expected WAV output at %q: %v", sfxWav, statErr)
	}
	sfxReport := decodeStructured[map[string]any](t, sfxRes)
	if sfxReport["passed"] != true {
		t.Fatalf("expected laser_arcade.sfx to pass, got %+v", sfxReport)
	}

	badSfxRes, err := session.CallTool(ctx, &mcp.CallToolParams{
		Name: "sfx_synthesize",
		Arguments: map[string]any{
			"dsl": "title \"Broken\"\ntype sfx\ninst b wave=nope vol=0.5\ntrack main b: A4:100ms\n",
		},
	})
	if err != nil {
		t.Fatalf("bad sfx_synthesize CallTool failed: %v", err)
	}
	if errTxt := callToolErrorText(t, badSfxRes); !strings.Contains(errTxt, "unsupported wave type") {
		t.Fatalf("expected broken sfx DSL to return IsError=true, got %q", errTxt)
	}

	// 3. music_synthesize (with folded minChannels / minDurationSec validation)
	musicWav := filepath.Join(tmpDir, "song.wav")
	musicStems := filepath.Join(tmpDir, "song.stems")
	musicDSL := `
title "MCP Test Song"
type song
bpm 120
time 4/4
inst lead wave=ym2612_brass vol=0.16 pan=-0.20
inst bass wave=ym2612_bass  vol=0.20 pan=0.00
track ch1 lead: C5:4 E5:4 G5:4 C6:4
track ch2 bass: C2:4 C2:4 G1:4 G1:4
`
	musicRes, err := session.CallTool(ctx, &mcp.CallToolParams{
		Name: "music_synthesize",
		Arguments: map[string]any{
			"dsl":          musicDSL,
			"soloTracks":   []string{"ch1"},
			"outWavPath":   musicWav,
			"outStemsPath": musicStems,
		},
	})
	if err != nil {
		t.Fatalf("music_synthesize CallTool failed: %v", err)
	}
	if _, statErr := os.Stat(musicWav); statErr != nil {
		t.Fatalf("expected music WAV output: %v", statErr)
	}
	if _, statErr := os.Stat(musicStems); statErr != nil {
		t.Fatalf("expected music stems output: %v", statErr)
	}
	musicReport := decodeStructured[map[string]any](t, musicRes)
	if musicReport["passed"] != true {
		t.Fatalf("expected music_synthesize to pass, got %+v", musicReport)
	}

	valRes, err := session.CallTool(ctx, &mcp.CallToolParams{
		Name: "music_synthesize",
		Arguments: map[string]any{
			"filePath":       filepath.Join("..", "tests", "fixtures", "music", "battle_theme.music"),
			"minChannels":    8,
			"minDurationSec": 30,
		},
	})
	if err != nil {
		t.Fatalf("music_synthesize(battle_theme) CallTool failed: %v", err)
	}
	valReport := decodeStructured[map[string]any](t, valRes)
	if valReport["passed"] != true {
		t.Fatalf("expected battle_theme.music validation to pass, got %+v", valReport)
	}

	// 4. sprite_compile
	compPng := filepath.Join(tmpDir, "compiled.png")
	compRes, err := session.CallTool(ctx, &mcp.CallToolParams{
		Name: "sprite_compile",
		Arguments: map[string]any{
			"filePath":   filepath.Join("..", "tests", "fixtures", "sprite", "black_cat_anime.sprite"),
			"outPngPath": compPng,
		},
	})
	if err != nil {
		t.Fatalf("sprite_compile CallTool failed: %v", err)
	}
	if _, statErr := os.Stat(compPng); statErr != nil {
		t.Fatalf("expected compiled PNG output: %v", statErr)
	}
	compReport := decodeStructured[map[string]any](t, compRes)
	if compReport["passed"] != true {
		t.Fatalf("expected sprite_compile to pass, got %+v", compReport)
	}

	// 7. sprite_normalize
	normPng := filepath.Join(tmpDir, "normalized.png")
	normRes, err := session.CallTool(ctx, &mcp.CallToolParams{
		Name: "sprite_normalize",
		Arguments: map[string]any{
			"filePath":   filepath.Join("..", "tests", "fixtures", "sprite", "black_cat_anime.png"),
			"cols":       4,
			"rows":       8,
			"outPngPath": normPng,
		},
	})
	if err != nil {
		t.Fatalf("sprite_normalize CallTool failed: %v", err)
	}
	if _, statErr := os.Stat(normPng); statErr != nil {
		t.Fatalf("expected normalized PNG output: %v", statErr)
	}
	normReport := decodeStructured[map[string]any](t, normRes)
	if normReport["totalFrames"] != float64(32) {
		t.Fatalf("expected 32 frames from black_cat_anime.png, got %v", normReport["totalFrames"])
	}

	// 6. image_generate & music_generate fail-fast validation and auth errors
	for _, key := range []string{
		"GEMINI_API_KEY",
		"GOOGLE_API_KEY",
		"GOOGLE_CLOUD_PROJECT",
		"GCP_PROJECT",
		"GOOGLE_CLOUD_LOCATION",
		"GOOGLE_GENAI_USE_ENTERPRISE",
		"GOOGLE_GENAI_USE_VERTEXAI",
		"GOOGLE_GEMINI_BASE_URL",
	} {
		t.Setenv(key, "")
	}
	t.Setenv("GOOGLE_APPLICATION_CREDENTIALS", filepath.Join(tmpDir, "nonexistent_adc.json"))

	badImgRes, err := session.CallTool(ctx, &mcp.CallToolParams{
		Name: "image_generate",
		Arguments: map[string]any{
			"prompt":  "pixel knight",
			"model":   "imagen-4.0-generate-001",
			"outPath": filepath.Join(tmpDir, "knight.png"),
		},
	})
	if err != nil {
		t.Fatalf("image_generate CallTool failed: %v", err)
	}
	if errTxt := callToolErrorText(t, badImgRes); !strings.Contains(errTxt, "August 17, 2026") {
		t.Fatalf("expected Imagen shutdown message, got %q", errTxt)
	}

	badImgRes2, err := session.CallTool(ctx, &mcp.CallToolParams{
		Name: "image_generate",
		Arguments: map[string]any{
			"prompt":     "pixel knight",
			"model":      "nano-banana-2.1",
			"resolution": "512px",
			"outPath":    filepath.Join(tmpDir, "knight.png"),
		},
	})
	if err != nil {
		t.Fatalf("image_generate CallTool failed: %v", err)
	}
	if errTxt := callToolErrorText(t, badImgRes2); !strings.Contains(errTxt, "nano-banana-2") {
		t.Fatalf("expected 512px guard message, got %q", errTxt)
	}

	noAuthImgRes, err := session.CallTool(ctx, &mcp.CallToolParams{
		Name: "image_generate",
		Arguments: map[string]any{
			"prompt":  "pixel knight",
			"outPath": filepath.Join(tmpDir, "knight.png"),
		},
	})
	if err != nil {
		t.Fatalf("image_generate CallTool failed: %v", err)
	}
	if errTxt := callToolErrorText(t, noAuthImgRes); !strings.Contains(errTxt, "GEMINI_API_KEY") || !strings.Contains(errTxt, "global") {
		t.Fatalf("expected fail-fast auth error, got %q", errTxt)
	}

	badMusRes, err := session.CallTool(ctx, &mcp.CallToolParams{
		Name: "music_generate",
		Arguments: map[string]any{
			"prompt":  "synthwave boss theme",
			"model":   "lyria-002",
			"outPath": filepath.Join(tmpDir, "boss.mp3"),
		},
	})
	if err != nil {
		t.Fatalf("music_generate CallTool failed: %v", err)
	}
	if errTxt := callToolErrorText(t, badMusRes); !strings.Contains(errTxt, "retired model") {
		t.Fatalf("expected retired Lyria model error, got %q", errTxt)
	}

	badMusRes2, err := session.CallTool(ctx, &mcp.CallToolParams{
		Name: "music_generate",
		Arguments: map[string]any{
			"prompt":  "arcade loop",
			"model":   "lyria-3-clip",
			"outPath": filepath.Join(tmpDir, "loop.wav"),
		},
	})
	if err != nil {
		t.Fatalf("music_generate CallTool failed: %v", err)
	}
	if errTxt := callToolErrorText(t, badMusRes2); !strings.Contains(errTxt, "lyria-3.5") {
		t.Fatalf("expected wav model guard error, got %q", errTxt)
	}

	noAuthMusRes, err := session.CallTool(ctx, &mcp.CallToolParams{
		Name: "music_generate",
		Arguments: map[string]any{
			"prompt":  "arcade loop",
			"outPath": filepath.Join(tmpDir, "loop.mp3"),
		},
	})
	if err != nil {
		t.Fatalf("music_generate CallTool failed: %v", err)
	}
	if errTxt := callToolErrorText(t, noAuthMusRes); !strings.Contains(errTxt, "GEMINI_API_KEY") || !strings.Contains(errTxt, "GOOGLE_CLOUD_PROJECT") {
		t.Fatalf("expected fail-fast auth error, got %q", errTxt)
	}

	// End-to-end MCP tool call roundtrip for image_generate and music_generate
	pngData := makeMinimalPNG(t, 8, 6)
	mp3Data := []byte("ID3-mock-mp3")
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var reqBody map[string]any
		_ = json.NewDecoder(r.Body).Decode(&reqBody)
		modelName, _ := reqBody["model"].(string)

		w.Header().Set("Content-Type", "application/json")
		if strings.HasPrefix(modelName, "lyria") {
			_ = json.NewEncoder(w).Encode(map[string]any{
				"id":     "mcp-mus-1",
				"status": "completed",
				"steps": []any{
					map[string]any{
						"type": "model_output",
						"content": []any{
							map[string]any{"type": "audio", "data": base64.StdEncoding.EncodeToString(mp3Data), "mime_type": "audio/mp3"},
						},
					},
				},
			})
			return
		}
		if strings.Contains(r.URL.Path, "generateContent") {
			_ = json.NewEncoder(w).Encode(map[string]any{
				"candidates": []any{
					map[string]any{
						"content": map[string]any{
							"role": "model",
							"parts": []any{
								map[string]any{
									"inlineData": map[string]any{
										"mimeType": "image/png",
										"data":     base64.StdEncoding.EncodeToString(pngData),
									},
								},
							},
						},
					},
				},
			})
			return
		}
		_ = json.NewEncoder(w).Encode(map[string]any{
			"id":     "mcp-img-1",
			"status": "completed",
			"steps": []any{
				map[string]any{
					"type": "model_output",
					"content": []any{
						map[string]any{"type": "image", "data": base64.StdEncoding.EncodeToString(pngData), "mime_type": "image/png"},
					},
				},
			},
		})
	}))
	defer srv.Close()

	t.Setenv("GEMINI_API_KEY", "test-mcp-key")
	t.Setenv("GOOGLE_GEMINI_BASE_URL", srv.URL)

	imgOut := filepath.Join(tmpDir, "gen_sprite.png")
	imgCallRes, err := session.CallTool(ctx, &mcp.CallToolParams{
		Name: "image_generate",
		Arguments: map[string]any{
			"prompt":  "16-bit slime sprite",
			"outPath": imgOut,
		},
	})
	if err != nil {
		t.Fatalf("image_generate CallTool failed: %v", err)
	}
	imgReport := decodeStructured[map[string]any](t, imgCallRes)
	if imgReport["width"] != float64(8) || imgReport["height"] != float64(6) {
		t.Fatalf("unexpected image dimensions in report: %+v", imgReport)
	}
	sourcesSlice, ok := imgReport["groundingSources"].([]any)
	if !ok || len(sourcesSlice) != 0 {
		t.Fatalf("expected non-nil empty groundingSources array, got %#v", imgReport["groundingSources"])
	}

	musOut := filepath.Join(tmpDir, "gen_theme.mp3")
	musCallRes, err := session.CallTool(ctx, &mcp.CallToolParams{
		Name: "music_generate",
		Arguments: map[string]any{
			"prompt":  "16-bit dungeon loop",
			"outPath": musOut,
		},
	})
	if err != nil {
		t.Fatalf("music_generate CallTool failed: %v", err)
	}
	musReport := decodeStructured[map[string]any](t, musCallRes)
	if musReport["format"] != "mp3" || musReport["bytesWritten"] != float64(len(mp3Data)) {
		t.Fatalf("unexpected music report: %+v", musReport)
	}
}

func TestPlaytestMCPAppMetadataAndResources(t *testing.T) {
	ctx := context.Background()
	session, svc := connectInMemoryMCP(t)

	toolsRes, err := session.ListTools(ctx, nil)
	if err != nil {
		t.Fatalf("ListTools failed: %v", err)
	}
	var openTool *mcp.Tool
	for _, tool := range toolsRes.Tools {
		if tool.Name == "open_playtest" {
			openTool = tool
			break
		}
	}
	if openTool == nil {
		t.Fatalf("open_playtest tool missing")
	}

	metaBytes, err := json.Marshal(openTool.Meta)
	if err != nil {
		t.Fatalf("marshal open_playtest meta: %v", err)
	}
	metaStr := string(metaBytes)
	if strings.Contains(metaStr, `"_meta"`) {
		t.Fatalf("open_playtest Meta double-nested _meta: %s", metaStr)
	}
	if !strings.Contains(metaStr, `"ui://playtest/app.html"`) ||
		!strings.Contains(metaStr, `"ui/resourceUri":"ui://playtest/app.html"`) ||
		!strings.Contains(metaStr, `"aux_pane"`) ||
		strings.Contains(metaStr, `"global"`) {
		t.Fatalf("open_playtest Meta must include resourceUri, legacy ui/resourceUri, and aux_pane entrypoint without global: %s", metaStr)
	}

	// Verify ui://playtest/app.html resource & CSP frameDomains without double-nesting _meta
	resList, err := session.ListResources(ctx, nil)
	if err != nil {
		t.Fatalf("ListResources failed: %v", err)
	}
	var appRes *mcp.Resource
	for _, r := range resList.Resources {
		if r.URI == playtestAppURI {
			appRes = r
			break
		}
	}
	if appRes == nil || appRes.MIMEType != playtestAppMime {
		t.Fatalf("missing ui://playtest/app.html resource with MIME %q: %+v", playtestAppMime, appRes)
	}
	resMetaBytes, err := json.Marshal(appRes.Meta)
	if err != nil {
		t.Fatalf("marshal resource meta: %v", err)
	}
	if strings.Contains(string(resMetaBytes), `"_meta"`) ||
		!strings.Contains(string(resMetaBytes), svc.Origin()) ||
		!strings.Contains(string(resMetaBytes), `"frameDomains"`) ||
		!strings.Contains(string(resMetaBytes), `"connectDomains"`) {
		t.Fatalf("unexpected resource _meta (must include frameDomains + connectDomains with %q and no nested _meta): %s", svc.Origin(), string(resMetaBytes))
	}

	readRes, err := session.ReadResource(ctx, &mcp.ReadResourceParams{URI: playtestAppURI})
	if err != nil {
		t.Fatalf("ReadResource(ui://playtest/app.html) failed: %v", err)
	}
	if len(readRes.Contents) != 1 || readRes.Contents[0].MIMEType != playtestAppMime || strings.TrimSpace(readRes.Contents[0].Text) == "" {
		t.Fatalf("unexpected ReadResource contents for ui://playtest/app.html: %+v", readRes.Contents)
	}

	// Verify open_playtest works with empty {} arguments (for "+" menu launches)
	// and never leaks the loopback secret token into structuredContent.
	openRes, err := session.CallTool(ctx, &mcp.CallToolParams{
		Name:      "open_playtest",
		Arguments: map[string]any{},
	})
	if err != nil {
		t.Fatalf("open_playtest({}) failed: %v", err)
	}
	rawOpenJSON, err := json.Marshal(openRes.StructuredContent)
	if err != nil {
		t.Fatalf("marshal open_playtest structuredContent: %v", err)
	}
	if strings.Contains(string(rawOpenJSON), svc.Token()) || strings.Contains(string(rawOpenJSON), "captureUploadUrl") {
		t.Fatalf("open_playtest structuredContent must never leak loopback token or upload URL: %s", string(rawOpenJSON))
	}
	openOut := decodeStructured[OpenPlaytestOutput](t, openRes)
	if openOut.RunnerOrigin != svc.Origin() || openOut.Pkg != "." {
		t.Fatalf("unexpected open_playtest({}) output: %+v", openOut)
	}

	// Verify app-only playtest_get_state delivers token-free upload URL, UploadToken, Theme, and read-only EnvStatus
	// resolved via media.InspectAuthStatus without leaking secret API keys.
	t.Setenv("GEMINI_API_KEY", "AIzaSy-SUPER-SECRET-TEST-KEY-99999")
	t.Setenv("GOOGLE_GENAI_USE_ENTERPRISE", "")
	t.Setenv("GOOGLE_GENAI_USE_VERTEXAI", "")
	t.Setenv("GOOGLE_CLOUD_PROJECT", "")
	t.Setenv("GCP_PROJECT", "")
	stateRes, err := session.CallTool(ctx, &mcp.CallToolParams{
		Name:      "playtest_get_state",
		Arguments: map[string]any{},
	})
	if err != nil {
		t.Fatalf("playtest_get_state({}) failed: %v", err)
	}
	stateOut := decodeStructured[PlaytestStateOutput](t, stateRes)
	if stateOut.RunnerOrigin != svc.Origin() ||
		stateOut.CaptureUploadURL != svc.CaptureUploadURL() ||
		strings.Contains(stateOut.CaptureUploadURL, "token=") ||
		stateOut.UploadToken != svc.Token() ||
		stateOut.Theme != playtest.DefaultTheme ||
		!stateOut.EnvStatus.GenAIConfigured ||
		stateOut.EnvStatus.GenAIMode != "Gemini API key" ||
		strings.Contains(stateOut.EnvStatus.GenAIDetail, "SUPER-SECRET") ||
		strings.Contains(stateOut.EnvStatus.GenAIDetail, "AIzaSy") ||
		stateOut.EnvStatus.GoToolchain == "" {
		t.Fatalf("unexpected playtest_get_state({}) output: %+v", stateOut)
	}

	// Verify playtest_set_preferences persists theme override and reflects in playtest_get_state
	prefRes, err := session.CallTool(ctx, &mcp.CallToolParams{
		Name:      "playtest_set_preferences",
		Arguments: map[string]any{"theme": "dark", "dvrDurationSec": 60},
	})
	if err != nil {
		t.Fatalf("playtest_set_preferences failed: %v", err)
	}
	prefOut := decodeStructured[playtest.PersistedState](t, prefRes)
	if prefOut.Theme != "dark" || prefOut.DvrDurationSec != 60 {
		t.Fatalf("unexpected playtest_set_preferences output: %+v", prefOut)
	}

	// Verify playtest_fs_info and playtest_fs_list simplified contracts
	fsInfoRes, err := session.CallTool(ctx, &mcp.CallToolParams{
		Name:      "playtest_fs_info",
		Arguments: map[string]any{},
	})
	if err != nil {
		t.Fatalf("playtest_fs_info failed: %v", err)
	}
	fsInfo := decodeStructured[playtest.FsInfo](t, fsInfoRes)
	if fsInfo.DefaultDir == "" || fsInfo.HomeDir != "" {
		t.Fatalf("unexpected playtest_fs_info output (DefaultDir must be set and bare HomeDir omitted): %+v", fsInfo)
	}

	fsListDir := t.TempDir()
	fsListRes, err := session.CallTool(ctx, &mcp.CallToolParams{
		Name:      "playtest_fs_list",
		Arguments: map[string]any{"dir": fsListDir},
	})
	if err != nil {
		t.Fatalf("playtest_fs_list failed: %v", err)
	}
	fsList := decodeStructured[playtest.FsList](t, fsListRes)
	if fsList.DefaultPkg != "." || len(fsList.Packages) == 0 {
		t.Fatalf("unexpected playtest_fs_list output: %+v", fsList)
	}

	// Verify loopback HTTP capture upload via X-Playtest-Token header & binary resource template readback
	pngData := makeMinimalPNG(t, 4, 4)
	uploadReq, err := http.NewRequest(http.MethodPost, stateOut.CaptureUploadURL+"?filename=smoke-bug.png", bytes.NewReader(pngData))
	if err != nil {
		t.Fatalf("build capture upload request: %v", err)
	}
	uploadReq.Header.Set("Content-Type", "image/png")
	uploadReq.Header.Set("X-Playtest-Token", stateOut.UploadToken)
	uploadResp, err := http.DefaultClient.Do(uploadReq)
	if err != nil {
		t.Fatalf("POST capture upload failed: %v", err)
	}
	defer func() { _ = uploadResp.Body.Close() }()
	if uploadResp.StatusCode != http.StatusOK {
		t.Fatalf("expected 200 from POST capture upload, got %d", uploadResp.StatusCode)
	}
	var saved playtest.SaveCaptureOutput
	if err := json.NewDecoder(uploadResp.Body).Decode(&saved); err != nil {
		t.Fatalf("decode capture upload response: %v", err)
	}

	capRead, err := session.ReadResource(ctx, &mcp.ReadResourceParams{URI: saved.ResourceURI})
	if err != nil {
		t.Fatalf("ReadResource(%q) failed: %v", saved.ResourceURI, err)
	}
	if len(capRead.Contents) != 1 || !bytes.Equal(capRead.Contents[0].Blob, pngData) || capRead.Contents[0].MIMEType != "image/png" {
		t.Fatalf("captured PNG mismatch via MCP resource read")
	}

	if _, err := session.ReadResource(ctx, &mcp.ReadResourceParams{URI: "playtest://captures/00000000000000000000000000000000/missing.png"}); err == nil {
		t.Fatalf("expected error reading missing capture resource")
	}
}

func TestOpenPlaytestWorkspaceDiscovery(t *testing.T) {
	ctx := context.Background()

	// 1. Persisted LastWorkspace restoration (including stale LastPkg fallback recovery)
	session, svc := connectInMemoryMCP(t)
	gameWS := filepath.Join(t.TempDir(), "my-game")
	demoPkgDir := filepath.Join(gameWS, "examples", "demo")
	if err := os.MkdirAll(demoPkgDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(gameWS, "go.mod"), []byte("module example.com/mygame\n\ngo 1.26\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(demoPkgDir, "main.go"), []byte("package main\nfunc main() {}\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	stalePkg := "./cmd/deleted"
	if _, err := svc.UpdatePreferences(&gameWS, &stalePkg, nil, nil, nil); err != nil {
		t.Fatalf("UpdatePreferences failed: %v", err)
	}

	openRes, err := session.CallTool(ctx, &mcp.CallToolParams{
		Name:      "open_playtest",
		Arguments: map[string]any{},
	})
	if err != nil {
		t.Fatalf("open_playtest({}) failed: %v", err)
	}
	openOut := decodeStructured[OpenPlaytestOutput](t, openRes)
	if openOut.Workspace != gameWS || openOut.Pkg != "./examples/demo" || !openOut.HasGoMod {
		t.Fatalf("expected open_playtest({}) to restore LastWorkspace and recover stale pkg, got %+v", openOut)
	}

	// Confirm playtest_fs_info also reflects the restored workspace
	fsInfoRes, err := session.CallTool(ctx, &mcp.CallToolParams{
		Name:      "playtest_fs_info",
		Arguments: map[string]any{},
	})
	if err != nil {
		t.Fatalf("playtest_fs_info failed: %v", err)
	}
	fsInfo := decodeStructured[playtest.FsInfo](t, fsInfoRes)
	if fsInfo.WorkspaceDir != gameWS || fsInfo.DefaultDir != gameWS {
		t.Fatalf("expected playtest_fs_info to return %q, got %+v", gameWS, fsInfo)
	}
}

func TestPlaytestBuildEmitsProgressNotifications(t *testing.T) {
	ctx := context.Background()
	svc, err := playtest.NewService(playtest.Config{DataDir: t.TempDir()})
	if err != nil {
		t.Fatalf("playtest.NewService failed: %v", err)
	}
	t.Cleanup(func() { _ = svc.Close() })

	var progressEvents []*mcp.ProgressNotificationParams
	server := NewServer(svc)
	client := mcp.NewClient(&mcp.Implementation{Name: "progress-client", Version: "0.1.0"}, &mcp.ClientOptions{
		ProgressNotificationHandler: func(_ context.Context, req *mcp.ProgressNotificationClientRequest) {
			if req != nil && req.Params != nil {
				progressEvents = append(progressEvents, req.Params)
			}
		},
	})

	srvT, cliT := mcp.NewInMemoryTransports()
	if _, err := server.Connect(ctx, srvT, nil); err != nil {
		t.Fatalf("server.Connect failed: %v", err)
	}
	session, err := client.Connect(ctx, cliT, nil)
	if err != nil {
		t.Fatalf("client.Connect failed: %v", err)
	}
	t.Cleanup(func() { _ = session.Close() })

	gameDir := filepath.Join(t.TempDir(), "progress_game")
	if err := os.MkdirAll(gameDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(gameDir, "go.mod"), []byte("module example.com/progress_game\n\ngo 1.26\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(gameDir, "main.go"), []byte("package main\nfunc main() {}\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	params := &mcp.CallToolParams{
		Name: "playtest_build",
		Arguments: map[string]any{
			"workspace": gameDir,
			"pkg":       ".",
		},
	}
	params.SetProgressToken("build-tok-1")

	res, err := session.CallTool(ctx, params)
	if err != nil {
		t.Fatalf("playtest_build with progress token failed: %v", err)
	}
	out := decodeStructured[playtest.BuildResult](t, res)
	if !out.OK {
		t.Fatalf("expected playtest_build OK=true, got %+v", out)
	}
	if len(progressEvents) < 2 {
		t.Fatalf("expected at least 2 progress notifications (start + finish), got %d (%+v)", len(progressEvents), progressEvents)
	}
	if progressEvents[0].ProgressToken != "build-tok-1" || progressEvents[len(progressEvents)-1].Progress != 100 {
		t.Fatalf("unexpected progress events: %+v", progressEvents)
	}
}

func TestMCPConfigSettingsAndReload(t *testing.T) {
	ctx := context.Background()
	for _, key := range []string{
		"GEMINI_API_KEY",
		"GOOGLE_API_KEY",
		"GOOGLE_CLOUD_PROJECT",
		"GCP_PROJECT",
		"GOOGLE_CLOUD_LOCATION",
		"GOOGLE_CLOUD_REGION",
		"GOOGLE_GENAI_USE_ENTERPRISE",
		"GOOGLE_GENAI_USE_VERTEXAI",
		"GOOGLE_APPLICATION_CREDENTIALS",
		"GOOGLE_GEMINI_BASE_URL",
		"GOOGLE_VERTEX_BASE_URL",
	} {
		t.Setenv(key, "")
	}
	t.Setenv("GOOGLE_APPLICATION_CREDENTIALS", filepath.Join(t.TempDir(), "nonexistent_adc.json"))

	session, svc := connectInMemoryMCP(t)

	// 1. Save MCP config with API key via playtest_reload_mcp and ensure secret is never echoed back.
	const secretKey = "super-secret-settings-key-12345"
	reloadRes, err := session.CallTool(ctx, &mcp.CallToolParams{
		Name: "playtest_reload_mcp",
		Arguments: map[string]any{
			"authMode":            "apikey",
			"googleCloudProject":  "my-game-gcp-proj",
			"googleCloudLocation": "us-central1",
			"geminiApiKey":        secretKey,
		},
	})
	if err != nil {
		t.Fatalf("playtest_reload_mcp failed: %v", err)
	}
	rawReloadJSON, _ := json.Marshal(reloadRes)
	if strings.Contains(string(rawReloadJSON), secretKey) {
		t.Fatalf("playtest_reload_mcp leaked raw geminiApiKey in response: %s", string(rawReloadJSON))
	}
	reloaded := decodeStructured[PlaytestStateOutput](t, reloadRes)
	if reloaded.ReloadedAt == "" {
		t.Fatalf("expected non-empty reloadedAt timestamp")
	}
	if reloaded.MCPConfig.AuthMode != "apikey" ||
		reloaded.MCPConfig.GoogleCloudProject != "my-game-gcp-proj" ||
		reloaded.MCPConfig.GoogleCloudLocation != "us-central1" ||
		!reloaded.MCPConfig.HasGeminiAPIKey {
		t.Fatalf("unexpected MCPConfig after reload: %+v", reloaded.MCPConfig)
	}
	if !reloaded.EnvStatus.GenAIConfigured || reloaded.EnvStatus.GenAIMode != "Gemini API key" {
		t.Fatalf("expected Gemini API key configured from Settings, got %+v", reloaded.EnvStatus)
	}

	// 2. Verify playtest_get_state and playtest_set_preferences also never leak the secret key.
	getRes, err := session.CallTool(ctx, &mcp.CallToolParams{
		Name:      "playtest_get_state",
		Arguments: map[string]any{},
	})
	if err != nil {
		t.Fatalf("playtest_get_state failed: %v", err)
	}
	if raw, _ := json.Marshal(getRes); strings.Contains(string(raw), secretKey) {
		t.Fatalf("playtest_get_state leaked raw geminiApiKey: %s", string(raw))
	}

	prefRes, err := session.CallTool(ctx, &mcp.CallToolParams{
		Name: "playtest_set_preferences",
		Arguments: map[string]any{
			"googleCloudLocation": "europe-west4",
		},
	})
	if err != nil {
		t.Fatalf("playtest_set_preferences failed: %v", err)
	}
	if raw, _ := json.Marshal(prefRes); strings.Contains(string(raw), secretKey) {
		t.Fatalf("playtest_set_preferences leaked raw geminiApiKey: %s", string(raw))
	}
	prefView := decodeStructured[playtest.PersistedStateView](t, prefRes)
	if prefView.MCPConfig.GoogleCloudLocation != "europe-west4" || !prefView.MCPConfig.HasGeminiAPIKey {
		t.Fatalf("unexpected PersistedStateView: %+v", prefView)
	}

	// 3. Verify image_generate authenticates using the Settings-stored API key (with empty env vars).
	var sawAPIKeyHeader string
	pngBytes := makeMinimalPNG(t, 4, 4)
	apiSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		sawAPIKeyHeader = r.Header.Get("x-goog-api-key")
		w.Header().Set("Content-Type", "application/json")
		if strings.Contains(r.URL.Path, "generateContent") {
			_ = json.NewEncoder(w).Encode(map[string]any{
				"candidates": []any{
					map[string]any{
						"content": map[string]any{
							"role": "model",
							"parts": []any{
								map[string]any{
									"inlineData": map[string]any{
										"mimeType": "image/png",
										"data":     base64.StdEncoding.EncodeToString(pngBytes),
									},
								},
							},
						},
					},
				},
			})
			return
		}
		_ = json.NewEncoder(w).Encode(map[string]any{
			"id":     "inter-settings-key",
			"status": "completed",
			"steps": []any{
				map[string]any{
					"type": "model_output",
					"content": []any{
						map[string]any{
							"type":      "image",
							"data":      base64.StdEncoding.EncodeToString(pngBytes),
							"mime_type": "image/png",
						},
					},
				},
			},
		})
	}))
	defer apiSrv.Close()
	t.Setenv("GOOGLE_GEMINI_BASE_URL", apiSrv.URL)

	outImg := filepath.Join(t.TempDir(), "settings_auth.png")
	imgRes, err := session.CallTool(ctx, &mcp.CallToolParams{
		Name: "image_generate",
		Arguments: map[string]any{
			"prompt":  "pixel sword",
			"outPath": outImg,
		},
	})
	if err != nil {
		t.Fatalf("image_generate with Settings API key failed: %v", err)
	}
	if imgRes.IsError {
		t.Fatalf("expected image_generate success, got error: %s", callToolErrorText(t, imgRes))
	}
	if sawAPIKeyHeader != secretKey {
		t.Fatalf("expected x-goog-api-key=%q from Settings, got %q", secretKey, sawAPIKeyHeader)
	}

	// 4. External edits to playtest-state.json are picked up by playtest_reload_mcp({}).
	statePath := filepath.Join(svc.DataDir(), "playtest-state.json")
	rawOnDisk, err := os.ReadFile(statePath)
	if err != nil {
		t.Fatalf("read playtest-state.json: %v", err)
	}
	updatedOnDisk := strings.Replace(string(rawOnDisk), "my-game-gcp-proj", "disk-edited-proj", 1)
	if err := os.WriteFile(statePath, []byte(updatedOnDisk), 0o600); err != nil {
		t.Fatalf("write playtest-state.json: %v", err)
	}

	diskReloadRes, err := session.CallTool(ctx, &mcp.CallToolParams{
		Name:      "playtest_reload_mcp",
		Arguments: map[string]any{},
	})
	if err != nil {
		t.Fatalf("playtest_reload_mcp({}) failed: %v", err)
	}
	diskReloaded := decodeStructured[PlaytestStateOutput](t, diskReloadRes)
	if diskReloaded.MCPConfig.GoogleCloudProject != "disk-edited-proj" {
		t.Fatalf("expected playtest_reload_mcp to reload disk edit, got %+v", diskReloaded.MCPConfig)
	}

	// 5. Clearing the API key updates HasGeminiAPIKey and EnvStatus immediately.
	clearRes, err := session.CallTool(ctx, &mcp.CallToolParams{
		Name: "playtest_reload_mcp",
		Arguments: map[string]any{
			"clearGeminiApiKey": true,
		},
	})
	if err != nil {
		t.Fatalf("playtest_reload_mcp(clearGeminiApiKey) failed: %v", err)
	}
	cleared := decodeStructured[PlaytestStateOutput](t, clearRes)
	if cleared.MCPConfig.HasGeminiAPIKey {
		t.Fatalf("expected HasGeminiAPIKey=false after clearing")
	}
	if cleared.EnvStatus.GenAIConfigured || cleared.EnvStatus.GenAIMode != "Missing API key" {
		t.Fatalf("expected Missing API key status in forced apikey mode, got %+v", cleared.EnvStatus)
	}
}
