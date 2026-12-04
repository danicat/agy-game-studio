<p align="left">
  <img src="assets/logo.svg" alt="Game Studio logo" width="64" height="64" />
</p>

# Game Studio (`agy-game-studio`)

**Game Studio** (`v0.7.0`) is a 2D game development plugin for [Google Antigravity](https://antigravity.google), Go, and [Ebitengine](https://ebitengine.org/). It bundles 4 game-dev skills, a single Go MCP server, and a 60 FPS WebAssembly playtest side pane with rolling 2-minute DVR video capture.

![Game Studio running Neon Bastion at 60 FPS](assets/playtest-studio-live.png)

## Install and quickstart

Prebuilt GitHub Releases ship the Go MCP binary (`bin/agy-game-studio-mcp`) with the side-pane UI built in. You do not need Node.js or Python to install a release. You only need Go (`1.26+` recommended) to compile Ebitengine games to WebAssembly (`GOOS=js GOARCH=wasm`).

### macOS and Linux

```bash
curl -fsSL https://raw.githubusercontent.com/danicat/agy-game-studio/main/scripts/install.sh | bash
```

To pin a version or custom folder:

```bash
./scripts/install.sh --version v0.7.0 --dir ~/.gemini/config/plugins/agy-game-studio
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

## Bundled skills (4)

| Skill | Purpose |
| :--- | :--- |
| [`game-design`](skills/game-design/SKILL.md) | Runs a Socratic design interview, writes `GDD.md`, and coordinates the end-to-end build workflow across art, audio, engineering, and Playtest. |
| [`game-art`](skills/game-art/SKILL.md) | Guides Character Sheets, per-action chroma-key sprite strips, Master Atlas stitching (`sprite_normalize`), parallax backdrops, animated water, and `.sprite` DSL compilation. |
| [`game-audio`](skills/game-audio/SKILL.md) | Guides 8-to-10 channel `.music` soundtracks (`@delay`, `@lpf` sweeps), BGM-key-matched multi-cue `.sfx` banks, and Lyria 3 studio tracks. |
| [`ebitengineer`](skills/ebitengineer/SKILL.md) | Pure Go and Ebitengine v2 engineering: modular `internal/` architecture, PNG+Aseprite JSON `AnimationController`, priority PCM mixer, Kage shaders, headless 600-frame progression tests, and WASM builds. |

## MCP tools (`game-studio`, 7 model-visible)

| Tool | What it does |
| :--- | :--- |
| `open_playtest` | Opens or updates the 60 FPS Ebitengine WASM Playtest side pane (`eager: true`). |
| `image_generate` | Generates or edits character sheets, parallax planes, and chroma-key sprite strips with Google Nano Banana models. |
| `sprite_normalize` | Strips chroma-key backgrounds with exterior flood-fill, anchors torso/feet, stitches per-action strips, and exports PNG, standard Aseprite JSON, `.sprite`, `.aseprite`, QA preview, and GIF sheets. |
| `sprite_compile` | Compiles `.sprite` specs into packed PNG sheets, standard Aseprite JSON manifests, `.aseprite` files, previews, and GIF animations. |
| `music_synthesize` | Synthesizes, validates (`minChannels`, `minDurationSec`), and analyzes `.music` scores into sample-exact 16-bit 44.1 kHz stereo WAV files and optional track stems. |
| `sfx_synthesize` | Synthesizes and validates `.sfx` cues or multi-cue `sfx "<name>"` banks into 16-bit 44.1 kHz stereo WAV files. |
| `music_generate` | Generates 44.1 kHz stereo songs and soundtracks with Google Lyria 3 models. |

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
