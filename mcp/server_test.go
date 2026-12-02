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

	if initRes := session.InitializeResult(); initRes == nil || initRes.ServerInfo == nil || initRes.ServerInfo.Version != "0.6.0" {
		t.Fatalf("expected server version 0.6.0, got %+v", initRes)
	}
	if initRes := session.InitializeResult(); initRes.Capabilities == nil || initRes.Capabilities.Resources == nil {
		t.Fatalf("expected server Resources capability to be advertised, got %+v", initRes.Capabilities)
	}

	// 1. Verify all 10 model-only asset tools + 6 Playtest MCP App tools are registered
	toolsRes, err := session.ListTools(ctx, nil)
	if err != nil {
		t.Fatalf("ListTools failed: %v", err)
	}
	byName := make(map[string]*mcp.Tool, len(toolsRes.Tools))
	for _, tool := range toolsRes.Tools {
		byName[tool.Name] = tool
	}
	modelOnlyTools := []string{
		"sound_presets",
		"music_synthesize",
		"music_validate",
		"sfx_synthesize",
		"sprite_inspect",
		"sprite_compile",
		"sprite_normalize",
		"sprite_extract_palette",
		"image_generate",
		"music_generate",
	}
	appOnlyTools := []string{
		"playtest_get_state",
		"playtest_build",
		"playtest_set_preferences",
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
		if tool.OutputSchema == nil {
			t.Fatalf("%s missing OutputSchema", mediaTool)
		}
	}

	// 2. sound_presets
	presetsRes, err := session.CallTool(ctx, &mcp.CallToolParams{
		Name:      "sound_presets",
		Arguments: map[string]any{},
	})
	if err != nil {
		t.Fatalf("sound_presets CallTool failed: %v", err)
	}
	presets := decodeStructured[SoundPresetsOutput](t, presetsRes)
	if len(presets.SFXPresets) != 18 {
		t.Fatalf("expected 18 SFX presets, got %d", len(presets.SFXPresets))
	}
	if len(presets.MusicPresets.WaveTypes) == 0 || len(presets.MusicPresets.YM2612Presets) == 0 {
		t.Fatalf("expected non-empty music presets catalog")
	}

	tmpDir := t.TempDir()

	// 3. sfx_synthesize (valid + invalid syntax)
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
	badSfx := decodeStructured[map[string]any](t, badSfxRes)
	if badSfx["passed"] != false {
		t.Fatalf("expected broken sfx DSL to return passed=false, got %+v", badSfx)
	}

	// 4. music_synthesize & music_validate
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
		Name: "music_validate",
		Arguments: map[string]any{
			"filePath": filepath.Join("..", "tests", "fixtures", "music", "battle_theme.music"),
		},
	})
	if err != nil {
		t.Fatalf("music_validate CallTool failed: %v", err)
	}
	valReport := decodeStructured[map[string]any](t, valRes)
	if valReport["passed"] != true {
		t.Fatalf("expected battle_theme.music validation to pass, got %+v", valReport)
	}

	// 5. sprite_inspect (.sprite and .aseprite)
	inspPng := filepath.Join(tmpDir, "inspect.png")
	inspRes, err := session.CallTool(ctx, &mcp.CallToolParams{
		Name: "sprite_inspect",
		Arguments: map[string]any{
			"filePath":   filepath.Join("..", "tests", "fixtures", "sprite", "black_cat_anime.aseprite"),
			"outPngPath": inspPng,
		},
	})
	if err != nil {
		t.Fatalf("sprite_inspect CallTool failed: %v", err)
	}
	if _, statErr := os.Stat(inspPng); statErr != nil {
		t.Fatalf("expected inspected PNG output: %v", statErr)
	}
	inspReport := decodeStructured[map[string]any](t, inspRes)
	if inspReport["passed"] != true {
		t.Fatalf("expected sprite_inspect to pass, got %+v", inspReport)
	}

	// 6. sprite_compile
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

	// 8. sprite_extract_palette
	palRes, err := session.CallTool(ctx, &mcp.CallToolParams{
		Name: "sprite_extract_palette",
		Arguments: map[string]any{
			"filePath": filepath.Join("..", "tests", "fixtures", "sprite", "black_cat_anime.png"),
			"numRamps": 4,
		},
	})
	if err != nil {
		t.Fatalf("sprite_extract_palette CallTool failed: %v", err)
	}
	palReport := decodeStructured[map[string]any](t, palRes)
	if palReport["dsl"] == "" {
		t.Fatalf("expected non-empty ramp DSL from sprite_extract_palette")
	}

	// 9 & 10. image_generate & music_generate fail-fast validation and auth errors
	for _, key := range []string{
		"GEMINI_API_KEY",
		"GOOGLE_API_KEY",
		"GOOGLE_CLOUD_PROJECT",
		"GCP_PROJECT",
		"GOOGLE_CLOUD_LOCATION",
		"GOOGLE_GENAI_USE_ENTERPRISE",
		"GOOGLE_GENAI_USE_VERTEXAI",
		"GOOGLE_APPLICATION_CREDENTIALS",
		"GOOGLE_GEMINI_BASE_URL",
	} {
		t.Setenv(key, "")
	}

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

	// 2. Client ListRoots discovery (prefers Go module root over plain non-Go directory)
	plainRoot := filepath.Join(t.TempDir(), "notes")
	if err := os.MkdirAll(plainRoot, 0o755); err != nil {
		t.Fatal(err)
	}
	rootsSvc, err := playtest.NewService(playtest.Config{DataDir: t.TempDir()})
	if err != nil {
		t.Fatalf("playtest.NewService failed: %v", err)
	}
	t.Cleanup(func() { _ = rootsSvc.Close() })

	rootsServer := NewServer(rootsSvc)
	rootsClient := mcp.NewClient(&mcp.Implementation{Name: "roots-client", Version: "0.1.0"}, &mcp.ClientOptions{
		Capabilities: &mcp.ClientCapabilities{
			RootsV2: &mcp.RootCapabilities{},
		},
	})
	rootsClient.AddRoots(
		&mcp.Root{URI: "file://" + plainRoot, Name: "notes"},
		&mcp.Root{URI: "file://" + gameWS, Name: "my-game"},
	)

	srvT, cliT := mcp.NewInMemoryTransports()
	if _, err := rootsServer.Connect(ctx, srvT, nil); err != nil {
		t.Fatalf("rootsServer.Connect failed: %v", err)
	}
	rootsSession, err := rootsClient.Connect(ctx, cliT, &mcp.ClientSessionOptions{ProtocolVersion: "2025-11-25"})
	if err != nil {
		t.Fatalf("rootsClient.Connect failed: %v", err)
	}
	t.Cleanup(func() { _ = rootsSession.Close() })

	rootsOpenRes, err := rootsSession.CallTool(ctx, &mcp.CallToolParams{
		Name:      "open_playtest",
		Arguments: map[string]any{},
	})
	if err != nil {
		t.Fatalf("open_playtest({}) with roots failed: %v", err)
	}
	rootsOpenOut := decodeStructured[OpenPlaytestOutput](t, rootsOpenRes)
	if rootsOpenOut.Workspace != gameWS || rootsOpenOut.Pkg != "./examples/demo" || !rootsOpenOut.HasGoMod {
		t.Fatalf("expected ListRoots to select Go workspace %q (./examples/demo), got %+v", gameWS, rootsOpenOut)
	}

	// Confirm playtest_fs_info also reflects the discovered workspace
	fsInfoRes, err := rootsSession.CallTool(ctx, &mcp.CallToolParams{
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

	// 3. SEP-2577 protocol-version guard skips ListRoots when ProtocolVersion >= "2026-07-28"
	if shouldSkipListRoots("") || shouldSkipListRoots("2025-03-26") || shouldSkipListRoots("2025-11-25") {
		t.Fatalf("expected pre-SEP-2577 protocol versions to allow ListRoots")
	}
	if !shouldSkipListRoots("2026-07-28") || !shouldSkipListRoots("2026-10-01") {
		t.Fatalf("expected ProtocolVersion >= 2026-07-28 to skip ListRoots per SEP-2577")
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
