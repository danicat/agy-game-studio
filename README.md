<p align="left">
  <img src="assets/logo.svg" alt="Game Studio logo" width="64" height="64" />
</p>

# Game Studio (`agy-game-studio`)

**Game Studio** (`v0.6.1`) is a 2D game development plugin for [Google Antigravity](https://antigravity.google), Go, and [Ebitengine](https://ebitengine.org/). It bundles 8 game-dev skills, a single Go MCP server, and a 60 FPS WebAssembly playtest side pane with rolling 2-minute DVR video capture.

![Game Studio running Neon Bastion at 60 FPS](assets/playtest-studio-live.png)

## Install and quickstart

Prebuilt GitHub Releases ship the Go MCP binary (`bin/agy-game-studio-mcp`) with the side-pane UI built in. You do not need Node.js or Python to install a release. You only need Go (`1.26+` recommended) to compile Ebitengine games to WebAssembly (`GOOS=js GOARCH=wasm`).

### macOS and Linux

```bash
curl -fsSL https://raw.githubusercontent.com/danicat/agy-game-studio/main/scripts/install.sh | bash
```

To pin a version or custom folder:

```bash
./scripts/install.sh --version v0.6.1 --dir ~/.gemini/config/plugins/agy-game-studio
```

### Windows

Download `agy-game-studio_<version>_windows_<arch>.zip` from GitHub Releases and extract it into `%USERPROFILE%\.gemini\config\plugins\agy-game-studio`. Update `mcp_config.json` inside that folder so `command` points to `bin\agy-game-studio-mcp.exe` while keeping `"args": ["--data-dir=${PLUGIN_DATA}"]`.

### From source

```bash
git clone https://github.com/danicat/agy-game-studio.git
cd agy-game-studio
npm install && npm run build:mcp
ln -s "$(pwd)" ~/.gemini/config/plugins/agy-game-studio
```

### Enable and launch

1. Restart Antigravity once after installing a new plugin folder.
2. Turn on **Game Studio** under **Customizations -> Installed** (or run `agy plugin enable agy-game-studio`).
3. Open **Game Studio** from the Side Pane `+` menu or call `open_playtest` in chat.

Run `./scripts/check_env.sh` to check Go, `wasm_exec.js`, and AI auth.

### AI art and music setup (optional)

Built-in audio, sprites, and playtest run offline. To use `image_generate` (Nano Banana) and `music_generate` (Lyria), add your auth keys to your shell or `mcp_config.json` `env`:

```bash
# Option 1: Vertex AI / Google Cloud ADC
gcloud auth application-default login
export GOOGLE_CLOUD_PROJECT="your-gcp-project-id"
export GOOGLE_CLOUD_LOCATION="global"
export GOOGLE_GENAI_USE_ENTERPRISE="true"

# Option 2: Gemini API key
export GEMINI_API_KEY="your-api-key"
```

## Playtest side pane

The side pane compiles your Go game to WebAssembly and runs it at 60 FPS inside four compact zones:

- **Top bar**: Pick a Go project and main package, build and run, pause (`F8` or `` ` ``), mute audio, toggle console logs, show the on-screen gamepad, or open Settings (`⌘,`).
- **DVR and annotation bar** (visible while paused): Scrub frame by frame through a rolling 2-minute 60 FPS replay buffer. Mark up frames with boxes (`B`), arrows (`A`), freehand strokes (`P`), or text callouts (`T`).
- **Bottom Agent Dock**: Choose **Frame** (PNG screenshot) or **Clip** (`10s`, `30s`, `60s`, or `120s` H.264 MP4 with audio), toggle **Logs**, or send build error logs. Click **Attach** (`⇧⌘↵`) to queue items for your next message, or **Send** (`⌘↵`) to post a plain-text report right away.
- **Settings (`⌘,`)**: Shows read-only AI sign-in and Go compiler status (keys stay in your shell or `mcp_config.json`), per-project package and clip defaults, and theme (`Follow Host`, `Light`, or `Dark`).

## Bundled skills (8)

| Skill | Purpose |
| :--- | :--- |
| [`vibe-game-developer`](skills/vibe-game-developer/SKILL.md) | Coordinates the full 2D Go and Ebitengine workflow across all companion skills, asset tools, and Playtest. |
| [`game-design`](skills/game-design/SKILL.md) | Runs a focused design interview and writes a structured `GDD.md`. |
| [`ebitengineer`](skills/ebitengineer/SKILL.md) | Covers Go and Ebitengine architecture, scene state machines, `//go:embed` assets, Kage shaders, and WASM builds. |
| [`sprite-design`](skills/sprite-design/SKILL.md) | Authors `.sprite` DSL files, `.aseprite` binaries, sheet normalization, and palette ramps. |
| [`procedural-sfx`](skills/procedural-sfx/SKILL.md) | Compiles `.sfx` sound effects to 44.1 kHz stereo WAV files. |
| [`procedural-music`](skills/procedural-music/SKILL.md) | Compiles polyphonic `.music` soundtracks using YM2612 + SN76489 or macOS CoreAudio. |
| [`nano-banana`](skills/nano-banana/SKILL.md) | Generates character sheets, chroma-key sprite grids, and backgrounds with `image_generate`. |
| [`lyria`](skills/lyria/SKILL.md) | Generates 44.1 kHz stereo tracks and songs with `music_generate`. |

## MCP tools (`game-studio`)

| Tool | What it does |
| :--- | :--- |
| `open_playtest` | Opens or updates the 60 FPS Ebitengine WASM Playtest side pane. |
| `sound_presets` | Lists built-in SFX presets, music wave types, FM patches, and tempo markings. |
| `sfx_synthesize` | Synthesizes and validates `.sfx` cues into 16-bit 44.1 kHz stereo WAV files. |
| `music_synthesize` | Synthesizes `.music` scores into 16-bit 44.1 kHz stereo WAV files and optional track stems. |
| `music_validate` | Checks `.music` scores for channel count, duration, drift, and consonance rules. |
| `sprite_inspect` | Inspects `.sprite`, `.aseprite`, or `.png` sheets and optionally renders a PNG preview. |
| `sprite_compile` | Compiles `.sprite` specs into packed PNG sheets, JSON manifests, `.aseprite` files, and GIF previews. |
| `sprite_normalize` | Strips chroma-key backgrounds, centers and grounds frames, and exports ready-to-embed sprite sheets. |
| `sprite_extract_palette` | Extracts 4-step shading ramps from a reference image as `.sprite` directives. |
| `image_generate` | Generates or edits game art and sprite sheets with Google Nano Banana models. |
| `music_generate` | Generates stereo game soundtracks and songs with Google Lyria models. |

Games embed all baked `.png`, `.json`, `.wav`, and `.mp3` files with Go's `//go:embed`, so compiled binaries and `game.wasm` run with zero external file I/O.

## Local development and testing

```bash
npm install
npm run build:mcp
npm run typecheck
npm test
(cd mcp && go vet ./... && go test ./...)
agy plugin validate --strict .
```

- **Fast UI reload**: Set `AGY_PLAYTEST_APP_HTML=/path/to/agy-game-studio/mcp/playtest/assets/app.html`, run `npm run build:mcp:ui`, and reopen the Playtest pane to load edits without rebuilding Go.
- **Full rebuild**: Run `npm run build:mcp` and restart the `game-studio` MCP server in Antigravity.

## About and license

DISCLAIMER: I AM NOT A GAME DEVELOPER.

<img src="assets/chibi_dani_oops.png" alt="Chibi Dani Oops" width="280" />

Built by [Daniela Petruzalek](https://linkedin.com/in/petruzalek), Developer Relations Engineer at Google. Licensed under Apache-2.0. This is not an officially supported Google product.

---

<p align="center">
  <a href="https://github.com/danicat/agy-paint-studio">← Paint Studio</a>
  &nbsp;&nbsp;|&nbsp;&nbsp;
  <a href="https://danicat.dev">=^.^= Cat-Verse Plugins</a>
  &nbsp;&nbsp;|&nbsp;&nbsp;
  <a href="https://github.com/danicat/speedgrapher">Speedgrapher →</a>
</p>
