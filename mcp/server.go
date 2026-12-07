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
	"context"
	"errors"
	"fmt"
	"net/url"
	"os"
	"strings"
	"time"

	"github.com/danicat/agy-game-studio/mcp/media"
	"github.com/danicat/agy-game-studio/mcp/music"
	"github.com/danicat/agy-game-studio/mcp/playtest"
	"github.com/danicat/agy-game-studio/mcp/sfx"
	"github.com/danicat/agy-game-studio/mcp/sprite"
	"github.com/modelcontextprotocol/go-sdk/mcp"
)

const (
	playtestAppURI         = "ui://playtest/app.html"
	playtestAppMime        = "text/html;profile=mcp-app"
	playtestCapturePattern = "playtest://captures/{captureId}/{filename}"
)

var version = "0.7.3"

// MusicSynthesizeInput defines arguments for the music_synthesize tool.
type MusicSynthesizeInput struct {
	DSL            string   `json:"dsl,omitempty" jsonschema:"Inline .music DSL text"`
	FilePath       string   `json:"filePath,omitempty" jsonschema:"Path to a .music file on disk used when dsl is omitted"`
	Apple          bool     `json:"apple,omitempty" jsonschema:"Render using macOS Apple CoreAudio real instruments"`
	SoloTracks     []string `json:"soloTracks,omitempty" jsonschema:"Optional list of track names to solo in the mixed output"`
	MuteTracks     []string `json:"muteTracks,omitempty" jsonschema:"Optional list of track names to mute in the mixed output"`
	OutWavPath     string   `json:"outWavPath,omitempty" jsonschema:"Optional output path to write the synthesized 16-bit 44.1 kHz stereo WAV file"`
	OutStemsPath   string   `json:"outStemsPath,omitempty" jsonschema:"Optional output path to write the packed binary per-track stems file"`
	MinChannels    int      `json:"minChannels,omitempty" jsonschema:"Optional minimum required channels for production BGM validation"`
	MinDurationSec float64  `json:"minDurationSec,omitempty" jsonschema:"Optional minimum required duration in seconds for production BGM validation"`
}

// SFXSynthesizeInput defines arguments for the sfx_synthesize tool.
type SFXSynthesizeInput struct {
	DSL        string `json:"dsl,omitempty" jsonschema:"Inline .sfx DSL text (single cue or multi-cue sfx \"<name>\" { ... } bank)"`
	FilePath   string `json:"filePath,omitempty" jsonschema:"Path to a .sfx file on disk used when dsl is omitted"`
	OutWavPath string `json:"outWavPath,omitempty" jsonschema:"Optional output path to write a single synthesized 16-bit 44.1 kHz stereo WAV file"`
	OutDir     string `json:"outDir,omitempty" jsonschema:"Optional output directory to write <name>.wav files for multi-cue sfx banks"`
}

// SpriteCompileInput defines arguments for the sprite_compile tool.
type SpriteCompileInput struct {
	DSL             string `json:"dsl,omitempty" jsonschema:"Inline .sprite DSL text"`
	FilePath        string `json:"filePath,omitempty" jsonschema:"Path to a .sprite file on disk or reference file providing base directory when dsl is inline"`
	BaseDir         string `json:"baseDir,omitempty" jsonschema:"Optional base directory for resolving relative sheet paths when dsl is inline"`
	OutPngPath      string `json:"outPngPath,omitempty" jsonschema:"Optional output path to write the packed PNG sprite sheet"`
	OutJsonPath     string `json:"outJsonPath,omitempty" jsonschema:"Optional output path to write an Aseprite-compatible JSON manifest"`
	OutAsepritePath string `json:"outAsepritePath,omitempty" jsonschema:"Optional output path to write a binary .aseprite file"`
	OutPreviewPath  string `json:"outPreviewPath,omitempty" jsonschema:"Optional output path to write a magnified nearest-neighbor preview PNG"`
	OutGifDir       string `json:"outGifDir,omitempty" jsonschema:"Optional output directory for per-tag animated GIF motion previews"`
	GifPrefix       string `json:"gifPrefix,omitempty" jsonschema:"Optional filename prefix for exported GIF previews"`
	Scale           int    `json:"scale,omitempty" jsonschema:"Magnification scale for preview and GIF exports (1 to 16)"`
}

// SpriteNormalizeInput defines arguments for the sprite_normalize tool.
type SpriteNormalizeInput struct {
	FilePath        string                       `json:"filePath,omitempty" jsonschema:"Single input sprite sheet PNG path"`
	FilePaths       []string                     `json:"filePaths,omitempty" jsonschema:"One or more uniform-grid input sprite sheet PNG paths to stitch and normalize"`
	Inputs          []sprite.NormalizeStripInput `json:"inputs,omitempty" jsonschema:"Heterogeneous per-action strip manifest [{path, cols, rows, tag, durationMs, loop}] to stitch into one Master Atlas"`
	FrameWidth      int                          `json:"frameWidth,omitempty" jsonschema:"Target frame width in pixels"`
	FrameHeight     int                          `json:"frameHeight,omitempty" jsonschema:"Target frame height in pixels"`
	Cols            int                          `json:"cols,omitempty" jsonschema:"Grid columns in each input image (when using filePath/filePaths)"`
	Rows            int                          `json:"rows,omitempty" jsonschema:"Grid rows in each input image (when using filePath/filePaths)"`
	Tolerance       *int                         `json:"tolerance,omitempty" jsonschema:"Background color key Manhattan tolerance (0 to 255, default 18)"`
	ChromaKey       string                       `json:"chromaKey,omitempty" jsonschema:"Optional explicit background chroma-key hex color (e.g. #00FF00, #FF00FF, #0000FF, #FF6600)"`
	PixelArt        bool                         `json:"pixelArt,omitempty" jsonschema:"Enable contrast-preserving (eye-preserving) pixel-art downsampling"`
	Center          *bool                        `json:"center,omitempty" jsonschema:"Anchor each frame horizontally to core torso mass (default true)"`
	Ground          *bool                        `json:"ground,omitempty" jsonschema:"Ground each frame bottom edge to frameHeight minus pad (default false)"`
	Pad             *int                         `json:"pad,omitempty" jsonschema:"Bottom padding in pixels when ground is true (default 2)"`
	DurationMs      int                          `json:"durationMs,omitempty" jsonschema:"Default frame duration in milliseconds (default 100)"`
	Tags            []string                     `json:"tags,omitempty" jsonschema:"Animation tag specs formatted as name:from:to[:duration_ms[:loop]]"`
	OutPngPath      string                       `json:"outPngPath,omitempty" jsonschema:"Optional output path for the normalized PNG sprite sheet"`
	OutJsonPath     string                       `json:"outJsonPath,omitempty" jsonschema:"Optional output path for the standard Aseprite JSON manifest"`
	OutSpritePath   string                       `json:"outSpritePath,omitempty" jsonschema:"Optional output path for the generated .sprite container file"`
	OutAsepritePath string                       `json:"outAsepritePath,omitempty" jsonschema:"Optional output path for the binary .aseprite file"`
	OutPreviewPath  string                       `json:"outPreviewPath,omitempty" jsonschema:"Optional output path for a magnified QA preview PNG with red baseline and anchor crosshairs"`
	OutGifDir       string                       `json:"outGifDir,omitempty" jsonschema:"Optional output directory for per-tag animated GIF motion previews"`
	GifPrefix       string                       `json:"gifPrefix,omitempty" jsonschema:"Optional filename prefix for exported GIF previews"`
	Scale           int                          `json:"scale,omitempty" jsonschema:"Magnification scale for preview and GIF exports"`
}

// ImageGenerateInput defines arguments for the image_generate tool.
type ImageGenerateInput struct {
	Prompt        string   `json:"prompt" jsonschema:"Text prompt describing the image to generate or edit"`
	Model         string   `json:"model,omitempty" jsonschema:"Image model ID or alias such as nano-banana-2.1 (default), nano-banana-2, nano-banana-2-lite, or nano-banana-pro"`
	AspectRatio   string   `json:"aspectRatio,omitempty" jsonschema:"Output aspect ratio (1:1 default, 1:4, 1:8, 2:3, 3:2, 3:4, 4:1, 4:3, 4:5, 5:4, 8:1, 9:16, 16:9, or 21:9)"`
	Resolution    string   `json:"resolution,omitempty" jsonschema:"Output image resolution (512px on nano-banana-2 only, 1K default, 2K, or 4K)"`
	APIMode       string   `json:"apiMode,omitempty" jsonschema:"API transport mode (models by default, or interactions)"`
	InputImages   []string `json:"inputImages,omitempty" jsonschema:"Optional list of up to 14 local reference image paths (.png, .jpg, .jpeg, .webp, .heic, or .heif)"`
	ThinkingLevel string   `json:"thinkingLevel,omitempty" jsonschema:"Optional thinking depth (minimal, medium on nano-banana-2.1 only, or high)"`
	Search        bool     `json:"search,omitempty" jsonschema:"Enable Google Web Search grounding (unsupported on nano-banana-2-lite)"`
	ImageSearch   bool     `json:"imageSearch,omitempty" jsonschema:"Enable Google Web and Image Search grounding (nano-banana-2.1 and nano-banana-2 only)"`
	OutPath       string   `json:"outPath" jsonschema:"Output file path where the generated image will be written"`
	Enterprise    bool     `json:"enterprise,omitempty" jsonschema:"Force Vertex AI or Gemini Enterprise Application Default Credentials"`
}

// MusicGenerateInput defines arguments for the music_generate tool.
type MusicGenerateInput struct {
	Prompt        string   `json:"prompt" jsonschema:"Text prompt describing the music style, instruments, tempo, key, structure, and optional lyrics"`
	Model         string   `json:"model,omitempty" jsonschema:"Music model ID or alias such as lyria-3.5 (default), lyria-3-clip-preview, or lyria-3-pro-preview"`
	Format        string   `json:"format,omitempty" jsonschema:"Audio container format (mp3 or wav; inferred from outPath extension when omitted; wav requires lyria-3.5 and interactions mode)"`
	APIMode       string   `json:"apiMode,omitempty" jsonschema:"API transport mode (interactions by default, or models)"`
	InputImages   []string `json:"inputImages,omitempty" jsonschema:"Optional list of up to 10 local reference image paths for visual mood inspiration"`
	OutPath       string   `json:"outPath" jsonschema:"Output audio file path (.wav or .mp3) where the generated music will be written"`
	OutLyricsPath string   `json:"outLyricsPath,omitempty" jsonschema:"Optional file path to save generated lyrics and song structure text"`
	Enterprise    bool     `json:"enterprise,omitempty" jsonschema:"Force Vertex AI or Gemini Enterprise Application Default Credentials"`
}

// OpenPlaytestInput defines optional arguments for opening or updating the Playtest UI pane.
type OpenPlaytestInput struct {
	Workspace string `json:"workspace,omitempty" jsonschema:"Optional Go Ebitengine project workspace directory path or file:// URI"`
	Pkg       string `json:"pkg,omitempty" jsonschema:"Optional relative Go main package path inside workspace (such as . or ./cmd/game)"`
	AutoBuild bool   `json:"autoBuild,omitempty" jsonschema:"Compile and launch the game automatically when opening the Playtest view"`
}

// OpenPlaytestOutput provides non-secret initial Playtest state to the MCP App iframe.
// Loopback upload tokens are never returned here so they never enter model trajectories;
// the iframe fetches them via the app-only playtest_get_state tool.
type OpenPlaytestOutput struct {
	Workspace      string   `json:"workspace"`
	Pkg            string   `json:"pkg"`
	Packages       []string `json:"packages"`
	HasGoMod       bool     `json:"hasGoMod"`
	AutoBuild      bool     `json:"autoBuild"`
	Muted          bool     `json:"muted"`
	DvrDurationSec int      `json:"dvrDurationSec"`
	Theme          string   `json:"theme"`
	RunnerOrigin   string   `json:"runnerOrigin"`
}

// PlaytestGetStateInput defines arguments for the app-only playtest_get_state tool.
type PlaytestGetStateInput struct{}

// PlaytestStateOutput delivers current Playtest state, MCP configuration (sanitized), env diagnostics, and loopback capture upload credentials strictly to the MCP App UI.
type PlaytestStateOutput struct {
	Workspace        string                 `json:"workspace"`
	Pkg              string                 `json:"pkg"`
	Packages         []string               `json:"packages"`
	HasGoMod         bool                   `json:"hasGoMod"`
	Muted            bool                   `json:"muted"`
	DvrDurationSec   int                    `json:"dvrDurationSec"`
	Theme            string                 `json:"theme"`
	RunnerOrigin     string                 `json:"runnerOrigin"`
	CaptureUploadURL string                 `json:"captureUploadUrl"`
	UploadToken      string                 `json:"uploadToken"`
	EnvStatus        playtest.EnvStatus     `json:"envStatus"`
	MCPConfig        playtest.MCPConfigView `json:"mcpConfig"`
	ReloadedAt       string                 `json:"reloadedAt,omitempty"`
}

// PlaytestBuildInput defines arguments for the app-only playtest_build tool.
type PlaytestBuildInput struct {
	Workspace string `json:"workspace" jsonschema:"Go project workspace directory path"`
	Pkg       string `json:"pkg,omitempty" jsonschema:"Optional relative Go main package path"`
}

// PlaytestSetPreferencesInput defines arguments for the app-only playtest_set_preferences tool.
type PlaytestSetPreferencesInput struct {
	Workspace           *string `json:"workspace,omitempty" jsonschema:"Active Go project workspace path"`
	Pkg                 *string `json:"pkg,omitempty" jsonschema:"Active Go main package relative path"`
	Muted               *bool   `json:"muted,omitempty" jsonschema:"Game audio mute preference"`
	DvrDurationSec      *int    `json:"dvrDurationSec,omitempty" jsonschema:"DVR video buffer duration in seconds (5 to 120, default 30)"`
	Theme               *string `json:"theme,omitempty" jsonschema:"UI appearance preference (host, light, or dark)"`
	AuthMode            *string `json:"authMode,omitempty" jsonschema:"MCP AI auth mode override (auto, vertex, or apikey)"`
	GoogleCloudProject  *string `json:"googleCloudProject,omitempty" jsonschema:"Google Cloud Project ID override for Vertex AI media generation"`
	GoogleCloudLocation *string `json:"googleCloudLocation,omitempty" jsonschema:"Google Cloud region override for Vertex AI media generation (e.g. global, us-central1)"`
	GeminiAPIKey        *string `json:"geminiApiKey,omitempty" jsonschema:"Optional Gemini Developer API key saved privately in plugin state"`
	ClearGeminiAPIKey   *bool   `json:"clearGeminiApiKey,omitempty" jsonschema:"When true, clears any saved Gemini API key from plugin state"`
}

// PlaytestReloadMCPInput defines arguments for the app-only playtest_reload_mcp tool.
type PlaytestReloadMCPInput struct {
	AuthMode            *string `json:"authMode,omitempty" jsonschema:"Optional MCP AI auth mode override (auto, vertex, or apikey) to save before reloading"`
	GoogleCloudProject  *string `json:"googleCloudProject,omitempty" jsonschema:"Optional Google Cloud Project ID override to save before reloading"`
	GoogleCloudLocation *string `json:"googleCloudLocation,omitempty" jsonschema:"Optional Google Cloud region override to save before reloading"`
	GeminiAPIKey        *string `json:"geminiApiKey,omitempty" jsonschema:"Optional Gemini Developer API key to save privately before reloading"`
	ClearGeminiAPIKey   *bool   `json:"clearGeminiApiKey,omitempty" jsonschema:"When true, clears any saved Gemini API key before reloading"`
}

// PlaytestFsInfoInput defines arguments for the app-only playtest_fs_info tool.
type PlaytestFsInfoInput struct {
	Workspace string `json:"workspace,omitempty" jsonschema:"Optional active workspace directory"`
}

// PlaytestFsListInput defines arguments for the app-only playtest_fs_list tool.
type PlaytestFsListInput struct {
	Dir string `json:"dir,omitempty" jsonschema:"Directory path to list"`
}

// NewServer constructs the Game Studio MCP server and registers all audio, sprite, media, and Playtest MCP App tools/resources.
func NewServer(playtestSvc *playtest.Service) *mcp.Server {
	if playtestSvc == nil {
		panic("playtest.Service is required to construct Game Studio MCP server")
	}

	server := mcp.NewServer(&mcp.Implementation{
		Name:    "agy-game-studio",
		Version: version,
	}, nil)

	appUIMeta := mcp.Meta{
		"ui": map[string]any{
			"prefersBorder": false,
			"csp": map[string]any{
				"frameDomains":   []string{playtestSvc.Origin()},
				"connectDomains": []string{playtestSvc.Origin()},
			},
		},
	}
	appOnlyMeta := mcp.Meta{
		"ui": map[string]any{
			"visibility": []string{"app"},
		},
	}
	modelOnlyMeta := mcp.Meta{
		"ui": map[string]any{
			"visibility": []string{"model"},
		},
	}
	playtestEntryMeta := mcp.Meta{
		"ui/resourceUri": playtestAppURI,
		"ui": map[string]any{
			"resourceUri": playtestAppURI,
			"visibility":  []string{"model", "app"},
		},
		"com.google.antigravity/ui": map[string]any{
			"entrypoints": []map[string]any{
				{"type": "aux_pane", "title": "Game Studio"},
			},
		},
	}

	server.AddResource(&mcp.Resource{
		URI:         playtestAppURI,
		Name:        "Game Studio Playtest UI",
		Title:       "Game Studio Playtest",
		Description: "Interactive 60 FPS Ebitengine WASM Playtest UI with configurable DVR scrubber and bug annotation canvas",
		MIMEType:    playtestAppMime,
		Meta:        appUIMeta,
	}, func(ctx context.Context, req *mcp.ReadResourceRequest) (*mcp.ReadResourceResult, error) {
		htmlDoc, err := playtestSvc.AppHTML()
		if err != nil {
			return nil, err
		}
		return &mcp.ReadResourceResult{
			Contents: []*mcp.ResourceContents{
				{
					URI:      req.Params.URI,
					MIMEType: playtestAppMime,
					Text:     htmlDoc,
					Meta:     appUIMeta,
				},
			},
		}, nil
	})

	server.AddResourceTemplate(&mcp.ResourceTemplate{
		URITemplate: playtestCapturePattern,
		Name:        "Playtest Bug Capture",
		Title:       "Playtest Screenshot or Configurable DVR MP4 Capture",
		Description: "Annotated PNG frame or configurable DVR H.264 MP4 video saved from Game Studio Playtest",
	}, func(ctx context.Context, req *mcp.ReadResourceRequest) (*mcp.ReadResourceResult, error) {
		parsed, err := url.Parse(req.Params.URI)
		if err != nil || parsed.Scheme != "playtest" || parsed.Host != "captures" {
			return nil, mcp.ResourceNotFoundError(req.Params.URI)
		}
		trimmedPath := strings.TrimPrefix(parsed.Path, "/")
		parts := strings.Split(trimmedPath, "/")
		if len(parts) != 2 || parts[0] == "" || parts[1] == "" {
			return nil, mcp.ResourceNotFoundError(req.Params.URI)
		}
		data, mimeType, err := playtestSvc.ReadCapture(parts[0], parts[1])
		if err != nil {
			if errors.Is(err, os.ErrNotExist) {
				return nil, mcp.ResourceNotFoundError(req.Params.URI)
			}
			return nil, err
		}
		return &mcp.ReadResourceResult{
			Contents: []*mcp.ResourceContents{
				{
					URI:      req.Params.URI,
					MIMEType: mimeType,
					Blob:     data,
				},
			},
		}, nil
	})

	mcp.AddTool(server, &mcp.Tool{
		Name:        "music_synthesize",
		Description: "Synthesize, validate, and analyze a .music DSL score to sample-exact 16-bit 44.1 kHz stereo WAV and optional per-track binary stems",
		Meta:        modelOnlyMeta,
	}, handleMusicSynthesize)

	mcp.AddTool(server, &mcp.Tool{
		Name:        "sfx_synthesize",
		Description: "Synthesize and validate a .sfx DSL sound effect cue or multi-cue sfx bank to 16-bit 44.1 kHz stereo WAV files",
		Meta:        modelOnlyMeta,
	}, handleSFXSynthesize)

	mcp.AddTool(server, &mcp.Tool{
		Name:        "sprite_compile",
		Description: "Compile a .sprite DSL specification and optionally export packed PNG sheets, Aseprite binaries, standard Aseprite JSON manifests, previews, and GIFs",
		Meta:        modelOnlyMeta,
	}, handleSpriteCompile)

	mcp.AddTool(server, &mcp.Tool{
		Name:        "sprite_normalize",
		Description: "Strip chroma-key backgrounds with exterior border flood-fill, anchor torso/feet, stitch per-action strips, and export normalized PNG, Aseprite JSON, .sprite, .aseprite, preview, and GIF sheets",
		Meta:        modelOnlyMeta,
	}, handleSpriteNormalize)

	mcp.AddTool(server, &mcp.Tool{
		Name:        "image_generate",
		Description: "Generate or edit game images, character sheets, parallax planes, and chroma-key sprite strips using Google Nano Banana models",
		Meta:        modelOnlyMeta,
	}, makeImageGenerateHandler(playtestSvc))

	mcp.AddTool(server, &mcp.Tool{
		Name:        "music_generate",
		Description: "Generate 44.1 kHz stereo songs, instrumental tracks, and soundtracks using Google Lyria 3 models",
		Meta:        modelOnlyMeta,
	}, makeMusicGenerateHandler(playtestSvc))

	mcp.AddTool(server, &mcp.Tool{
		Name:        "open_playtest",
		Title:       "Game Studio",
		Description: "Open or update the Game Studio 60 FPS Ebitengine WASM Playtest UI pane with optional project path and auto-build",
		Meta:        playtestEntryMeta,
	}, makeOpenPlaytestHandler(playtestSvc))

	mcp.AddTool(server, &mcp.Tool{
		Name:        "playtest_get_state",
		Description: "App-only: return current Playtest session state and loopback capture upload credentials",
		Meta:        appOnlyMeta,
	}, makePlaytestGetStateHandler(playtestSvc))

	mcp.AddTool(server, &mcp.Tool{
		Name:        "playtest_build",
		Description: "App-only: compile a Go Ebitengine workspace package to WASM for live Playtest execution",
		Meta:        appOnlyMeta,
	}, makePlaytestBuildHandler(playtestSvc))

	mcp.AddTool(server, &mcp.Tool{
		Name:        "playtest_set_preferences",
		Description: "App-only: eagerly persist active Playtest workspace, package, audio mute, DVR duration, theme, and MCP server config state",
		Meta:        appOnlyMeta,
	}, makePlaytestSetPreferencesHandler(playtestSvc))

	mcp.AddTool(server, &mcp.Tool{
		Name:        "playtest_reload_mcp",
		Description: "App-only: save optional MCP config changes, reload persisted state from disk, and re-verify AI credentials and Go toolchain",
		Meta:        appOnlyMeta,
	}, makePlaytestReloadMCPHandler(playtestSvc))

	mcp.AddTool(server, &mcp.Tool{
		Name:        "playtest_fs_info",
		Description: "App-only: return default quick-navigation directories for the Playtest project picker",
		Meta:        appOnlyMeta,
	}, makePlaytestFsInfoHandler(playtestSvc))

	mcp.AddTool(server, &mcp.Tool{
		Name:        "playtest_fs_list",
		Description: "App-only: list subdirectories and discover Go packages inside an allowed project folder",
		Meta:        appOnlyMeta,
	}, makePlaytestFsListHandler(playtestSvc))

	return server
}

func handleMusicSynthesize(_ context.Context, _ *mcp.CallToolRequest, in MusicSynthesizeInput) (*mcp.CallToolResult, music.SynthReport, error) {
	rep := music.Synthesize(music.SynthesizeOptions{
		DSL:            in.DSL,
		FilePath:       in.FilePath,
		Apple:          in.Apple,
		SoloTracks:     in.SoloTracks,
		MuteTracks:     in.MuteTracks,
		OutWavPath:     in.OutWavPath,
		OutStemsPath:   in.OutStemsPath,
		MinChannels:    in.MinChannels,
		MinDurationSec: in.MinDurationSec,
	})
	if !rep.Passed {
		errMsg := rep.Error
		if errMsg == "" && len(rep.Issues) > 0 {
			errMsg = strings.Join(rep.Issues, "; ")
		}
		if errMsg == "" {
			errMsg = "music synthesis validation failed"
		}
		return &mcp.CallToolResult{
			IsError: true,
			Content: []mcp.Content{&mcp.TextContent{Text: errMsg}},
		}, rep, nil
	}
	return nil, rep, nil
}

func handleSFXSynthesize(_ context.Context, _ *mcp.CallToolRequest, in SFXSynthesizeInput) (*mcp.CallToolResult, sfx.SynthReport, error) {
	rep := sfx.Synthesize(sfx.SynthesizeOptions{
		DSL:        in.DSL,
		FilePath:   in.FilePath,
		OutWavPath: in.OutWavPath,
		OutDir:     in.OutDir,
	})
	if !rep.Passed {
		errMsg := rep.Error
		if errMsg == "" && len(rep.Issues) > 0 {
			errMsg = strings.Join(rep.Issues, "; ")
		}
		if errMsg == "" {
			errMsg = "SFX synthesis validation failed"
		}
		return &mcp.CallToolResult{
			IsError: true,
			Content: []mcp.Content{&mcp.TextContent{Text: errMsg}},
		}, rep, nil
	}
	return nil, rep, nil
}

func handleSpriteCompile(_ context.Context, _ *mcp.CallToolRequest, in SpriteCompileInput) (*mcp.CallToolResult, sprite.SynthReport, error) {
	rep, err := sprite.Compile(sprite.CompileOptions{
		DSL:             in.DSL,
		FilePath:        in.FilePath,
		BaseDir:         in.BaseDir,
		OutPngPath:      in.OutPngPath,
		OutJsonPath:     in.OutJsonPath,
		OutAsepritePath: in.OutAsepritePath,
		OutPreviewPath:  in.OutPreviewPath,
		OutGifDir:       in.OutGifDir,
		GifPrefix:       in.GifPrefix,
		Scale:           in.Scale,
	})
	if err != nil {
		return nil, sprite.SynthReport{}, err
	}
	return nil, rep, nil
}

func handleSpriteNormalize(_ context.Context, _ *mcp.CallToolRequest, in SpriteNormalizeInput) (*mcp.CallToolResult, sprite.SynthReport, error) {
	filePaths := make([]string, 0, len(in.FilePaths)+1)
	for _, p := range in.FilePaths {
		if trimmed := strings.TrimSpace(p); trimmed != "" {
			filePaths = append(filePaths, trimmed)
		}
	}
	if len(filePaths) == 0 && strings.TrimSpace(in.FilePath) != "" {
		filePaths = append(filePaths, strings.TrimSpace(in.FilePath))
	}

	center := true
	if in.Center != nil {
		center = *in.Center
	}
	ground := false
	if in.Ground != nil {
		ground = *in.Ground
	}
	var tol int
	var hasTol bool
	if in.Tolerance != nil {
		tol = *in.Tolerance
		hasTol = true
	}
	var pad int
	var hasPad bool
	if in.Pad != nil {
		pad = *in.Pad
		hasPad = true
	}

	rep, err := sprite.Normalize(sprite.NormalizeOptionsInput{
		FilePaths:       filePaths,
		Inputs:          in.Inputs,
		FrameWidth:      in.FrameWidth,
		FrameHeight:     in.FrameHeight,
		Cols:            in.Cols,
		Rows:            in.Rows,
		Tolerance:       tol,
		HasTolerance:    hasTol,
		ChromaKey:       in.ChromaKey,
		PixelArt:        in.PixelArt,
		Center:          center,
		Ground:          ground,
		Pad:             pad,
		HasPad:          hasPad,
		DurationMs:      in.DurationMs,
		Tags:            in.Tags,
		OutPngPath:      in.OutPngPath,
		OutJsonPath:     in.OutJsonPath,
		OutSpritePath:   in.OutSpritePath,
		OutAsepritePath: in.OutAsepritePath,
		OutPreviewPath:  in.OutPreviewPath,
		OutGifDir:       in.OutGifDir,
		GifPrefix:       in.GifPrefix,
		Scale:           in.Scale,
	})
	if err != nil {
		return nil, sprite.SynthReport{}, err
	}
	return nil, rep, nil
}

func reportToolProgress(ctx context.Context, req *mcp.CallToolRequest, progress, total float64, message string) {
	if req == nil || req.Session == nil || req.Params == nil {
		return
	}
	tok := req.Params.GetProgressToken()
	if tok == nil {
		return
	}
	_ = req.Session.NotifyProgress(ctx, &mcp.ProgressNotificationParams{
		ProgressToken: tok,
		Progress:      progress,
		Total:         total,
		Message:       message,
	})
}

func mcpAuthOptions(svc *playtest.Service, enterprise bool) media.AuthOptions {
	if svc == nil {
		return media.AuthOptions{Enterprise: enterprise}
	}
	cfg := svc.GetState().MCPConfig
	return media.AuthOptions{
		Enterprise: enterprise,
		AuthMode:   cfg.AuthMode,
		Project:    cfg.GoogleCloudProject,
		Location:   cfg.GoogleCloudLocation,
		APIKey:     cfg.GeminiAPIKey,
	}
}

func makeImageGenerateHandler(svc *playtest.Service) mcp.ToolHandlerFor[ImageGenerateInput, media.ImageGenerateReport] {
	return func(ctx context.Context, req *mcp.CallToolRequest, in ImageGenerateInput) (*mcp.CallToolResult, media.ImageGenerateReport, error) {
		reportToolProgress(ctx, req, 0, 2, "Generating image with Nano Banana...")
		rep, err := media.GenerateImage(ctx, media.ImageOptions{
			Prompt:        in.Prompt,
			Model:         in.Model,
			AspectRatio:   in.AspectRatio,
			Resolution:    in.Resolution,
			APIMode:       in.APIMode,
			InputImages:   in.InputImages,
			ThinkingLevel: in.ThinkingLevel,
			Search:        in.Search,
			ImageSearch:   in.ImageSearch,
			OutPath:       in.OutPath,
			Auth:          mcpAuthOptions(svc, in.Enterprise),
		})
		if err != nil {
			return nil, media.ImageGenerateReport{GroundingSources: make([]string, 0)}, err
		}
		reportToolProgress(ctx, req, 2, 2, "Image generation complete")
		return nil, rep, nil
	}
}

func makeMusicGenerateHandler(svc *playtest.Service) mcp.ToolHandlerFor[MusicGenerateInput, media.MusicGenerateReport] {
	return func(ctx context.Context, req *mcp.CallToolRequest, in MusicGenerateInput) (*mcp.CallToolResult, media.MusicGenerateReport, error) {
		reportToolProgress(ctx, req, 0, 2, "Generating music with Lyria...")
		rep, err := media.GenerateMusic(ctx, media.MusicOptions{
			Prompt:        in.Prompt,
			Model:         in.Model,
			Format:        in.Format,
			APIMode:       in.APIMode,
			InputImages:   in.InputImages,
			OutPath:       in.OutPath,
			OutLyricsPath: in.OutLyricsPath,
			Auth:          mcpAuthOptions(svc, in.Enterprise),
		})
		if err != nil {
			return nil, media.MusicGenerateReport{}, err
		}
		reportToolProgress(ctx, req, 2, 2, "Music generation complete")
		return nil, rep, nil
	}
}

func resolveStoredWorkspace(svc *playtest.Service, st playtest.PersistedState, reqPkg string) (playtest.WorkspaceInfo, bool) {
	if st.LastWorkspace == "" {
		return playtest.WorkspaceInfo{}, false
	}
	stat, err := os.Stat(st.LastWorkspace)
	if err != nil || !stat.IsDir() {
		return playtest.WorkspaceInfo{}, false
	}
	fallbackPkg := reqPkg
	if fallbackPkg == "" {
		fallbackPkg = st.LastPkg
	}
	info, err := svc.ResolveWorkspace(st.LastWorkspace, fallbackPkg)
	if err != nil && reqPkg == "" && fallbackPkg != "" {
		info, err = svc.ResolveWorkspace(st.LastWorkspace, "")
	}
	if err != nil {
		return playtest.WorkspaceInfo{}, false
	}
	return info, true
}

func makeOpenPlaytestHandler(svc *playtest.Service) mcp.ToolHandlerFor[OpenPlaytestInput, OpenPlaytestOutput] {
	return func(ctx context.Context, req *mcp.CallToolRequest, in OpenPlaytestInput) (*mcp.CallToolResult, OpenPlaytestOutput, error) {
		st := svc.GetState()
		reqWS := strings.TrimSpace(in.Workspace)
		reqPkg := strings.TrimSpace(in.Pkg)

		out := OpenPlaytestOutput{
			Pkg:            ".",
			Packages:       []string{"."},
			AutoBuild:      in.AutoBuild,
			Muted:          st.Muted,
			DvrDurationSec: playtest.ClampDvrDurationSec(st.DvrDurationSec),
			Theme:          playtest.NormalizeTheme(st.Theme),
			RunnerOrigin:   svc.Origin(),
		}

		if reqWS != "" {
			info, err := svc.ResolveWorkspace(reqWS, reqPkg)
			if err != nil {
				return nil, OpenPlaytestOutput{}, err
			}
			out.Workspace = info.Workspace
			out.Pkg = info.Pkg
			out.Packages = info.Packages
			out.HasGoMod = info.HasGoMod

			_, _ = svc.UpdatePreferences(&info.Workspace, &info.Pkg, nil, nil, nil)
		} else if info, ok := resolveStoredWorkspace(svc, st, reqPkg); ok {
			out.Workspace = info.Workspace
			out.Pkg = info.Pkg
			out.Packages = info.Packages
			out.HasGoMod = info.HasGoMod
		}

		summary := "Opened Game Studio Playtest UI."
		if out.Workspace != "" {
			summary = fmt.Sprintf("Opened Game Studio Playtest UI for %s (%s).", out.Workspace, out.Pkg)
		}

		return &mcp.CallToolResult{
			Content: []mcp.Content{
				&mcp.TextContent{Text: summary},
			},
		}, out, nil
	}
}

func buildPlaytestStateOutput(ctx context.Context, svc *playtest.Service, st playtest.PersistedState, reloadedAt string) PlaytestStateOutput {
	authSt := media.InspectAuthStatusWithOptions(ctx, media.AuthOptions{
		AuthMode: st.MCPConfig.AuthMode,
		Project:  st.MCPConfig.GoogleCloudProject,
		Location: st.MCPConfig.GoogleCloudLocation,
		APIKey:   st.MCPConfig.GeminiAPIKey,
	})
	goToolchain, wasmReady := playtest.InspectGoToolchain(ctx)
	out := PlaytestStateOutput{
		Pkg:              ".",
		Packages:         []string{"."},
		Muted:            st.Muted,
		DvrDurationSec:   playtest.ClampDvrDurationSec(st.DvrDurationSec),
		Theme:            playtest.NormalizeTheme(st.Theme),
		RunnerOrigin:     svc.Origin(),
		CaptureUploadURL: svc.CaptureUploadURL(),
		UploadToken:      svc.Token(),
		EnvStatus: playtest.EnvStatus{
			GenAIMode:       authSt.Mode,
			GenAIConfigured: authSt.Configured,
			GenAIDetail:     authSt.Detail,
			GoToolchain:     goToolchain,
			WasmReady:       wasmReady,
		},
		MCPConfig:  st.MCPConfig.Sanitized(),
		ReloadedAt: reloadedAt,
	}

	if info, ok := resolveStoredWorkspace(svc, st, ""); ok {
		out.Workspace = info.Workspace
		out.Pkg = info.Pkg
		out.Packages = info.Packages
		out.HasGoMod = info.HasGoMod
	}

	return out
}

func makePlaytestGetStateHandler(svc *playtest.Service) mcp.ToolHandlerFor[PlaytestGetStateInput, PlaytestStateOutput] {
	return func(ctx context.Context, req *mcp.CallToolRequest, _ PlaytestGetStateInput) (*mcp.CallToolResult, PlaytestStateOutput, error) {
		st := svc.GetState()
		return nil, buildPlaytestStateOutput(ctx, svc, st, ""), nil
	}
}

func makePlaytestBuildHandler(svc *playtest.Service) mcp.ToolHandlerFor[PlaytestBuildInput, playtest.BuildResult] {
	return func(ctx context.Context, req *mcp.CallToolRequest, in PlaytestBuildInput) (*mcp.CallToolResult, playtest.BuildResult, error) {
		reportToolProgress(ctx, req, 0, 100, "Compiling Go WASM (GOOS=js GOARCH=wasm)...")

		done := make(chan struct{})
		defer close(done)
		if req != nil && req.Session != nil && req.Params != nil && req.Params.GetProgressToken() != nil {
			go func() {
				ticker := time.NewTicker(2 * time.Second)
				defer ticker.Stop()
				step := 10.0
				for {
					select {
					case <-done:
						return
					case <-ctx.Done():
						return
					case <-ticker.C:
						if step < 90 {
							step += 10
						}
						reportToolProgress(ctx, req, step, 100, "Compiling Go WASM...")
					}
				}
			}()
		}

		res, err := svc.CompileGoWasm(ctx, in.Workspace, in.Pkg)
		if err != nil {
			return nil, playtest.BuildResult{}, err
		}
		if res.OK {
			reportToolProgress(ctx, req, 100, 100, "WASM build ready")
		} else {
			reportToolProgress(ctx, req, 100, 100, "WASM compilation failed")
		}
		return nil, res, nil
	}
}

func makePlaytestSetPreferencesHandler(svc *playtest.Service) mcp.ToolHandlerFor[PlaytestSetPreferencesInput, playtest.PersistedStateView] {
	return func(_ context.Context, _ *mcp.CallToolRequest, in PlaytestSetPreferencesInput) (*mcp.CallToolResult, playtest.PersistedStateView, error) {
		var mcpUpd *playtest.MCPConfigUpdate
		if in.AuthMode != nil || in.GoogleCloudProject != nil || in.GoogleCloudLocation != nil || in.GeminiAPIKey != nil || in.ClearGeminiAPIKey != nil {
			mcpUpd = &playtest.MCPConfigUpdate{
				AuthMode:            in.AuthMode,
				GoogleCloudProject:  in.GoogleCloudProject,
				GoogleCloudLocation: in.GoogleCloudLocation,
				GeminiAPIKey:        in.GeminiAPIKey,
				ClearGeminiAPIKey:   in.ClearGeminiAPIKey,
			}
		}
		st, err := svc.UpdateAllPreferences(in.Workspace, in.Pkg, in.Muted, in.DvrDurationSec, in.Theme, mcpUpd)
		if err != nil {
			return nil, playtest.PersistedStateView{}, err
		}
		return nil, st.Sanitized(), nil
	}
}

func makePlaytestReloadMCPHandler(svc *playtest.Service) mcp.ToolHandlerFor[PlaytestReloadMCPInput, PlaytestStateOutput] {
	return func(ctx context.Context, _ *mcp.CallToolRequest, in PlaytestReloadMCPInput) (*mcp.CallToolResult, PlaytestStateOutput, error) {
		if in.AuthMode != nil || in.GoogleCloudProject != nil || in.GoogleCloudLocation != nil || in.GeminiAPIKey != nil || in.ClearGeminiAPIKey != nil {
			if _, err := svc.UpdateMCPConfig(playtest.MCPConfigUpdate{
				AuthMode:            in.AuthMode,
				GoogleCloudProject:  in.GoogleCloudProject,
				GoogleCloudLocation: in.GoogleCloudLocation,
				GeminiAPIKey:        in.GeminiAPIKey,
				ClearGeminiAPIKey:   in.ClearGeminiAPIKey,
			}); err != nil {
				return nil, PlaytestStateOutput{}, err
			}
		}
		st, err := svc.ReloadState()
		if err != nil {
			return nil, PlaytestStateOutput{}, err
		}
		reloadedAt := time.Now().UTC().Format(time.RFC3339)
		return nil, buildPlaytestStateOutput(ctx, svc, st, reloadedAt), nil
	}
}

func makePlaytestFsInfoHandler(svc *playtest.Service) mcp.ToolHandlerFor[PlaytestFsInfoInput, playtest.FsInfo] {
	return func(_ context.Context, _ *mcp.CallToolRequest, in PlaytestFsInfoInput) (*mcp.CallToolResult, playtest.FsInfo, error) {
		return nil, svc.GetFsInfo(in.Workspace), nil
	}
}

func makePlaytestFsListHandler(svc *playtest.Service) mcp.ToolHandlerFor[PlaytestFsListInput, playtest.FsList] {
	return func(_ context.Context, _ *mcp.CallToolRequest, in PlaytestFsListInput) (*mcp.CallToolResult, playtest.FsList, error) {
		res, err := svc.ListDir(in.Dir)
		if err != nil {
			return nil, playtest.FsList{}, err
		}
		return nil, res, nil
	}
}
