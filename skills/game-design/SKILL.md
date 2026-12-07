---
name: game-design
description: >
  Primary workflow router and interactive 2D Game Design Document (GDD.md)
  authoring guide for the agy-game-studio plugin. Coordinates end-to-end 2D
  game creation in Go and Ebitengine across game-design, game-art, game-audio,
  ebitengineer, and the 60 FPS WASM Playtest Side Pane (open_playtest).
license: Apache-2.0
metadata:
  category: game-dev
  tags: "gdd, mechanics, gamedev, 2d, prototyping, workflow, ebitengine"
  author: Daniela Petruzalek (daniela@danicat.dev)
  version: "0.7.2"
---

# Game Design and End-to-End 2D Game Lifecycle

Use this skill as the entry point for designing, planning, and building a 2D game in Go and Ebitengine with `agy-game-studio`. It handles Socratic **Game Design Document (`GDD.md`)** co-creation and routes execution cleanly across the 4 bundled skills and 7 model-visible `game-studio` MCP tools.

> [!IMPORTANT]
> **Genre-agnostic 2D design**:
> Never assume a 2D game uses side-scrolling gravity or platforming physics. Support every 2D genre: side-scrollers, top-down RPGs, bullet-heavens, deckbuilders, puzzle/board games, shmups, tactical grids, isometric `2:1` builders, and visual novels.

---

## 1. End-to-end build lifecycle

Follow these 5 phases in order. Do not write gameplay code before locking `GDD.md`, and do not open `open_playtest` before headless tests and the WASM build pass.

```text
Phase 1: game-design  -> Interview one decision at a time -> write GDD.md
Phase 2: game-art     -> Character Sheet -> per-action strips -> sprite_normalize / sprite_compile -> PNG + Aseprite JSON
Phase 3: game-audio   -> BGM (.music -> music_synthesize or Lyria -> music_generate) + multi-cue SFX bank (sfx_synthesize)
Phase 4: ebitengineer -> Embed assets via //go:embed -> build internal/ subsystems -> go test -race (600-frame headless test) + WASM build
Phase 5: open_playtest -> Launch 60 FPS WASM Playtest Side Pane -> inspect DVR MP4 / annotated bug captures
```

| Skill | Responsibility | MCP Tools Used |
| :--- | :--- | :--- |
| **`game-design`** | Socratic discovery, `GDD.md` authoring, and phase routing. | `open_playtest` |
| **`game-art`** | Character Sheets, per-action chroma-key strips, Master Atlas stitching, parallax planes, animated water, and `.sprite` DSL tiles/props. | `image_generate`, `sprite_normalize`, `sprite_compile` |
| **`game-audio`** | 8-to-10 channel `.music` BGM (`@delay`, `@lpf` sweeps), multi-cue `.sfx` banks tuned to BGM key, and Lyria 3 studio tracks. | `music_synthesize`, `sfx_synthesize`, `music_generate` |
| **`ebitengineer`** | Pure Go / Ebitengine v2 architecture, PNG+JSON `AnimationController`, 4-byte PCM priority mixer, Kage shaders, headless `Step(InputSnapshot)` tests, and WASM builds. | `open_playtest` |

---

## 2. Interactive co-creation protocol

Align on vision and constraints before generating assets or writing Go code:

1. **Ask one decision at a time**: Present one focused question per turn with a concrete genre-matched recommendation.
2. **Resolve dependencies in order**: Lock **Genre and Camera Projection** -> **Simulation and Core Loop** -> **Win/Loss Rules and Controls** -> **Visual Style, Resolution, and Art Pipeline** -> **Audio and Music Pipeline** -> **Scene Flow, HUD, and Save Storage**.
3. **Write `GDD.md` in the workspace root**: Compile confirmed choices using [`references/gdd_template.md`](references/gdd_template.md).

### Co-creation interview tree

```text
Branch 1: Core Concept, 2D Genre & Camera Projection
  ├── 1-sentence hook and primary inspiration
  ├── 2D genre (Side-Scroller, Top-Down RPG, Bullet-Heaven, Deckbuilder, Puzzle, Shmup, Tactics, Isometric 2:1, Visual Novel)
  └── Camera projection (2D Side-Profile, 3/4 Top-Down Ortho, Isometric 2:1 [26.565 deg], Front-Facing Ortho)

Branch 2: Simulation Model, Core Loop & Win/Loss Rules
  ├── Time model (Real-Time 60 TPS fixed timestep, Turn-Based, Discrete Grid-Step, Event/Narrative-Driven)
  ├── Core 30-second loop (Player Action -> Systemic Challenge -> Feedback/Progression)
  └── Quantitative Victory and Defeat conditions

Branch 3: Controls & Input Mapping
  ├── Target devices (Keyboard, Mouse/Pointer, Gamepad, Touch)
  └── Logical actions (Navigate/Move, Primary/Confirm, Secondary/Cancel, Special/Inspect, Pause)

Branch 4: Visual Art Direction, Resolution & Sprite Pipeline (game-art)
  ├── Virtual resolution (1280x720 2D HD/UI, 640x360 balanced, 320x180 retro pixel)
  ├── Sprite frame tier:
  │    ├── Native 2D HD (128x128 to 512x512, smooth premultiplied alpha, never upscaled)
  │    └── Retro Pixel Art (32x32 or 64x64, pixelArt: true eye-preserving downsampling)
  ├── Pipeline path:
  │    ├── Path A: Character Sheet -> per-action strips -> sprite_normalize (inputs manifest)
  │    ├── Path B: Pure-code .sprite SDF/pixel DSL via sprite_compile
  │    └── Path C: Hybrid (Path A for heroes/bosses/parallax + Path B for tilesets/projectiles/props)
  └── Entity animation tags (e.g., idle, walk, run, jump, fall, attack, hit, death)

Branch 5: Audio & Music Pipeline (game-audio)
  ├── SFX: Multi-cue .sfx bank via sfx_synthesize (outDir -> <name>.wav, tuned to BGM key)
  ├── BGM:
  │    ├── Option A: Procedural .music via music_synthesize (8-to-10 channels, YM2612/PSG or macOS apple: true, sample-exact loops)
  │    ├── Option B: AI studio music via music_generate (lyria-3.5 WAV or lyria-3-pro/clip MP3; full tracks, not gapless loops)
  │    └── Option C: Hybrid (Lyria for title/boss themes + procedural .music/.sfx for sample-exact stage loops and cues)
  └── Tempo (BPM), time signature, musical key, and SFX trigger map

Branch 6: Scene Flow, HUD & Verification (ebitengineer + open_playtest)
  ├── Scene FSM (Boot -> Title -> Gameplay -> Pause -> Victory / Game Over)
  ├── Save storage (desktop os.UserConfigDir() + WASM window.localStorage)
  └── Verification: go test -race ./... (including 600-frame headless Step test) + GOOS=js GOARCH=wasm build + open_playtest
```

---

## 3. Fail-fast rules across every phase

1. **Zero silent fallbacks**: If `image_generate`, `music_generate`, `sprite_normalize`, `sprite_compile`, `music_synthesize`, or `sfx_synthesize` returns an error (such as missing Gemini/Vertex credentials or a QA failure), stop immediately and report the exact error to the user. Never substitute colored rectangles, silent WAVs, or broken sheets.
2. **Bake ahead of time, embed with `//go:embed`**: Never invoke external APIs or synthesize audio at game runtime. Bake all `.png`, `.json`, `.wav`, `.mp3`, and `.ttf` files under `internal/assets/` and embed them into the Go binary.
3. **Verify before Playtest**: Always run `go test -race ./...` and `GOOS=js GOARCH=wasm go build -o /dev/null ./cmd/game` (or `.`) before calling `open_playtest`.

---

## 4. Pre-handoff checklist

Before moving from Phase 1 (`game-design`) to Phase 2 (`game-art`), verify `GDD.md` contains:

- [ ] Genre, camera projection, and simulation model (no unstated platformer assumptions).
- [ ] Quantitative win/loss rules and 30-second core loop.
- [ ] Logical input actions and target devices.
- [ ] Virtual resolution, sprite tier (`2D HD` vs `Pixel Art`), pipeline path (`A`, `B`, or `C`), and exact animation tags.
- [ ] Musical key, BPM, BGM mode (`procedural`, `Lyria`, or `hybrid`), and key-matched SFX cue list.
- [ ] Scene FSM, HUD anchors, save storage, and Playtest verification plan.
