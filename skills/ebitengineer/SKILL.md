---
name: ebitengineer
description: >
  Pure Go and Ebitengine (v2) engineering architecture for 2D games. Covers
  modular internal/ packages, scene state machines, virtual resolution scaling,
  zero-allocation draw loops, zero-dependency embedded PNG + standard Aseprite
  JSON AnimationController loading, 4-byte aligned 44.1 kHz stereo PCM audio
  mixing with cue priority and voice-capping, Kage shaders, decoupled
  InputSnapshot + headless 600-frame progression tests, and WASM builds for Playtest.
license: Apache-2.0
metadata:
  category: game-dev
  tags: "ebitengine, go, games, 2d, wasm, shaders, testing, animation, audio"
  author: Daniela Petruzalek (daniela@danicat.dev)
  version: "0.7.0"
---

# Ebitengine 2D Game Engineering (`ebitengineer`)

Pure Go engineering guidelines for building modular, high-performance, cross-platform 2D games (top-down, tactics, shmup, puzzle, isometric, deckbuilder, and platformer) with [Ebitengine v2](https://ebitengine.org/) (`github.com/hajimehoshi/ebiten/v2`).

---

## 1. Companion skills

- **`game-design`**: Authors `GDD.md` and orchestrates end-to-end game creation (`game-design` -> `game-art` -> `game-audio` -> `ebitengineer` -> `open_playtest`).
- **`game-art`**: Bakes `.png` + standard Aseprite `.json` (`meta.frameTags` with `from`, `to`, `direction`) via `image_generate`, `sprite_normalize`, and `sprite_compile`.
- **`game-audio`**: Bakes 4-byte aligned `44.1 kHz` stereo `.wav` / `.mp3` files via `music_synthesize`, `sfx_synthesize`, and `music_generate`.
- **`open_playtest`**: Launches the 60 FPS WebAssembly Playtest Side Pane with DVR MP4 and annotated PNG capture after tests and WASM builds pass.

---

## 2. Core architecture and fail-fast rules

1. **Modular `internal/` packages**: Split gameplay simulation (`internal/sim`), rendering (`internal/render`), audio (`internal/gameaudio`), input (`internal/input`), assets (`internal/assets`), and scene FSM (`internal/scene`). Never build a monolithic single-file game. See [`references/project_structure.md`](references/project_structure.md).
2. **Zero-dependency `//go:embed` baking**: Embed all `.png`, `.json`, `.wav`, `.mp3`, `.ttf`, and `.kage` assets in `internal/assets` via `embed.FS`. Validate every header and decode stream explicitly during `Boot`.
3. **Fail fast with zero silent fallbacks**: Never ignore errors (`_ = err`), never substitute `1x1` dummy textures when decoding fails, and never clamp invalid frame or tile IDs.
4. **Premultiplied alpha invariant**: In Go `color.RGBA`, every channel must satisfy `R <= A`, `G <= A`, `B <= A`. Never write `color.RGBA{255, 0, 0, 100}`; use `color.RGBA{100, 0, 0, 100}` or `color.NRGBA{255, 0, 0, 100}`.
5. **Fixed virtual canvas & 60 TPS**: Return constant 16:9 virtual dimensions from `Layout(outsideWidth, outsideHeight int)` (`320x180`, `640x360`, `1280x720`, or `1920x1080`), run at `ebiten.SetTPS(60)` with `dt = 1.0 / 60.0`, and support `F11` / `Alt+Enter` fullscreen toggling.

---

## 3. Embedded PNG + Aseprite JSON `AnimationController`

Use one zero-dependency loader for every sprite sheet exported by `sprite_normalize` or `sprite_compile` (no external `goaseprite` dependency required). Pre-slice all `ebiten.Image` sub-frames once at `Boot`, read standard Aseprite JSON (`frames[]` rectangles + `meta.frameTags` with `from`, `to`, `direction`), and drive playback with zero allocations inside `Draw()`:

```go
sheet, err := LoadAsepriteSheet(assets.FS, "hero.png", "hero.json")
if err != nil {
    return fmt.Errorf("boot: load hero sheet: %w", err)
}
ctrl, err := NewAnimationController(sheet)
if err != nil {
    return fmt.Errorf("boot: init hero anim: %w", err)
}
if err := ctrl.Play("idle"); err != nil {
    return err
}
```

- **Filtering**: Use `ebiten.FilterNearest` for pixel art (`32x32`, `64x64`) or `1:1` native 2D HD frames; use `ebiten.FilterLinear` when scaling down high-res `256x256` / `512x512` 2D HD art onto a smaller virtual canvas.
- Full copy-pasteable `LoadAsepriteSheet` and `AnimationController` implementation: [`references/sprite_animation_and_testing.md`](references/sprite_animation_and_testing.md).

---

## 4. 4-byte PCM audio mixer with cue priority and voice-capping

Create one `audio.NewContext(44100)` per process. All raw PCM streams in Ebitengine must use **16-bit signed little-endian stereo PCM (4 bytes per frame)**:

- Decode embedded `.wav` / `.mp3` buffers once at `Boot` and mask lengths and seek offsets with `&^ 3`.
- Cap concurrent SFX voices (`maxVoices`, e.g. 8), assign each cue a `Priority` (`1..10`) and `Cooldown` (`40ms..80ms`), and steal the lowest-priority active voice when the voice pool is full so explosions or pickups never clip or starve important cues.
- Unlock WebAssembly browser audio on the first user gesture and `Seek()` BGM to a 4-byte aligned byte offset (`((samples * 4) % loopLen) &^ 3`).
- Full priority mixer implementation: [`references/sprite_animation_and_testing.md`](references/sprite_animation_and_testing.md) and [`references/wasm_audio_and_persistence.md`](references/wasm_audio_and_persistence.md).

---

## 5. Decoupled `InputSnapshot` and headless 600-frame progression tests

Keep game simulation (`internal/sim`) completely free of `ebiten` imports so unit tests run headlessly under `go test -race` without an OpenGL/Metal window:

1. Define a plain value struct `InputSnapshot` (`MoveX, MoveY float64`, `ConfirmJustPressed, JumpPressed, JumpJustPressed, AttackJustPressed, PauseJustPressed bool`).
2. Advance all physics, AI, spawning, collision, scoring, and scene transitions inside `sim.Step(in InputSnapshot, dt float64)`.
3. In `ebiten.Game.Update()`, sample `ebiten` keys/gamepad into an `InputSnapshot` and pass it to `sim.Step(...)`.
4. Write a deterministic **600-frame (10-second) headless progression test** (`TestGameplayProgression600Frames`) that boots the simulation, drives scripted inputs across 600 ticks under `go test -race`, and asserts:
   - Zero panics and zero data races.
   - Expected state transitions (`Title -> Playing -> GameOver/Victory`).
   - Entity spawning, movement, collision/scoring increments, and clean reset.

Full `InputSnapshot` and 600-frame test template: [`references/sprite_animation_and_testing.md`](references/sprite_animation_and_testing.md).

---

## 6. Scene FSM, shaders, typography, and WASM verification

- **Scene FSM**: `Boot -> Title -> Gameplay -> Pause -> Victory / Game Over -> Title`. On `Exit()`, stop scene audio, clear transient input buffers, and flush particles/trauma.
- **Typography (`ebiten/v2/text/v2` only)**: Never use `ebitenutil.DebugPrint` for game UI or deprecated `text` v1. Load embedded TTF/OTF fonts via `text.NewGoTextFaceSource`.
- **Kage shaders (`//kage:unit pixels`)**: Always include `//kage:unit pixels` and pre-allocate `ebiten.DrawRectShaderOptions` and uniform maps at `Boot`.
- **Zero allocations in `Draw()`**: Never call `ebiten.NewImage()`, `SubImage()`, `ebiten.NewShader()`, or allocate slices/maps inside `Draw()`.
- **Mandatory verification before `open_playtest`**:

```bash
go test -race ./...
GOOS=js GOARCH=wasm go build -o /dev/null ./cmd/game
```

Once both commands pass cleanly, call `open_playtest` to launch the 60 FPS WASM Playtest Side Pane.

---

## 7. Engine reference modules

| Module | Reference File | Key Topics |
| :--- | :--- | :--- |
| **Sprite Animation, Priority Mixer & Headless Tests** | [`references/sprite_animation_and_testing.md`](references/sprite_animation_and_testing.md) | Zero-dependency PNG+Aseprite JSON `AnimationController`, priority/voice-capped PCM mixer, `InputSnapshot` + 600-frame `go test -race` test. |
| **Project structure** | [`references/project_structure.md`](references/project_structure.md) | Modular `internal/` layout and package boundaries. |
| **Camera and game feel** | [`references/camera_and_juice.md`](references/camera_and_juice.md) | `ebiten.GeoM` camera, exponential lerp, trauma shake, hitstop, springs, particle pools. |
| **Kage shaders and `text/v2`** | [`references/shaders_and_text_v2.md`](references/shaders_and_text_v2.md) | `//kage:unit pixels` shaders (2D lighting, CRT, hit-flash) and `text/v2` fonts. |
| **WASM audio and persistence** | [`references/wasm_audio_and_persistence.md`](references/wasm_audio_and_persistence.md) | 4-byte PCM alignment, WASM autoplay unlock, build-tagged desktop vs `localStorage` saves. |
| **UI and HUD** | [`references/ui_and_hud.md`](references/ui_and_hud.md) | Premultiplied alpha, 9-slice panels, anchoring, progress bars, `text/v2` buttons. |
| **Physics and collision** | [`references/physics_and_collision.md`](references/physics_and_collision.md) | Circle/AABB overlap, axis-separated sweeps, spatial hash grids, slopes. |
| **Tilemaps and levels** | [`references/tilemaps_and_levels.md`](references/tilemaps_and_levels.md) | Pre-sliced tilesets, frustum culling, isometric `2:1`, bitmask autotiling. |
| **Input action mapping** | [`references/input_action_mapping.md`](references/input_action_mapping.md) | Rebindable action maps, analog deadzones, zero-alloc gamepad polling. |
| **Entity management** | [`references/entity_management.md`](references/entity_management.md) | Pre-allocated slice pools, deferred deletion, SoA Light ECS. |
| **Pathfinding and AI** | [`references/pathfinding_and_ai.md`](references/pathfinding_and_ai.md) | Fail-fast A* pathfinding, steering behaviors, enemy FSMs. |
| **Server and Cloud Run** | [`references/server_architecture.md`](references/server_architecture.md) | WASM container build, hardened HTTP server, Cloud Run leaderboard API. |
