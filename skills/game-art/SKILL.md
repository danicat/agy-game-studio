---
name: game-art
description: >
  Unified 2D game art and sprite pipeline for Go and Ebitengine games using
  image_generate (Nano Banana), sprite_normalize, and sprite_compile. Covers
  Character Sheets, per-action Sprite Sheets, strictly unused chroma-key
  exterior flood-fill, torso/foot anchoring, native 2D HD preservation,
  eye-preserving pixel-art downsampling, multi-plane parallax backdrops,
  animated water, and procedural .sprite DSL assets.
license: Apache-2.0
metadata:
  category: game-dev
  tags: "sprites, art, nano-banana, aseprite, pixel-art, 2d-hd, parallax, chroma-key"
  author: Daniela Petruzalek (daniela@danicat.dev)
  version: "0.7.1"
---

# Game Art: 2D HD and Pixel-Art Sprite Pipeline

Use this skill when generating character sheets, per-action sprite strips, parallax backgrounds, animated water/props, or procedural `.sprite` DSL assets via the `game-studio` MCP tools (`image_generate`, `sprite_normalize`, and `sprite_compile`).

---

## 1. The 10 golden rules of the Game Art pipeline

Follow these rules in order for every character and visual asset:

1. **Character Sheet and Sprite Sheet are distinct artifacts**:
   - Generate **1 Character Sheet** per character first: high-resolution concept art showing full-body turnarounds (front, side, 3/4, back), expression headshots, props, and color swatches. Never ask for animation grids on a Character Sheet.
2. **One character per Sprite Sheet**:
   - Never pack multiple characters into the same generated sprite sheet. Give each character dedicated per-action strips so anatomy and proportions stay locked.
3. **4 to 6 poses per action strip (never cram 4 actions into one 4x4 grid)**:
   - Generate **per-action horizontal strips** (`4x1`, `5x1`, or `6x1`) using `aspectRatio: "4:1"` on `nano-banana-2.1` so every action (`idle`, `run`, `jump`, `attack`, `hit`, `death`) has clean silhouettes and custom frame counts.
   - Avoid `aspectRatio: "16:9"` when conditioning on a `16:9` Character Sheet, and include the prompt guardrail: *"Do not copy the reference Character Sheet layout; omit expression headshots, prop callouts, and color swatches."*
   - Stitch all strips into one Master Atlas with `sprite_normalize` using the `inputs` manifest (`inputs: [{path, cols, rows, tag, durationMs}]`).
4. **Single-side lateral design plus runtime mirroring**:
   - For side-view characters, design one facing direction (e.g. facing right) and flip horizontally in Ebitengine (`GeoM.Scale(-1, 1)`), unless the character is asymmetrical.
5. **Strictly unused chroma-key hue plus exterior border flood-fill**:
   - Pick a solid flat chroma-key background color (`#00FF00`, `#FF00FF`, `#0000FF`, or `#FF6600`) that does **not** appear anywhere on the character. Never use green (`#00FF00`) on a green-clad or green-eyed character; use `#FF00FF` or `#0000FF` instead.
   - Pass `chromaKey: "#FF00FF"` explicitly to `sprite_normalize`. `sprite_normalize` runs exterior border-seeded flood-fill with 1-2px boundary-only premultiplied-alpha edge unmixing so interior eyes, gems, and details stay 100% opaque.
6. **Fixed foot baseline and core torso anchor (zero baked jump whitespace)**:
   - Pass `ground: true` and `center: true` to `sprite_normalize`. It anchors X to **core torso mass** (so extending a sword or cape never makes the character lurch backward) and grounds feet cleanly to `frameHeight - pad` with **zero baked jump/fall air**. Physics owns Y displacement.
7. **Uniform scale across every action of a character**:
   - Pass all per-action strips for a character together in one `sprite_normalize` call (`inputs: [...]`) so a single `uniformScale` is shared across `idle`, `run`, `jump`, and `attack`. Never normalize actions in separate calls or the character will grow and shrink mid-animation.
8. **Native 2D HD preservation vs. eye-preserving pixel-art downsampling**:
   - For **2D HD** (`frameWidth >= 128`, `pixelArt: false`): `sprite_normalize` never upscales above `1.0` and uses Catmull-Rom downsampling with smooth premultiplied alpha.
   - For **Pixel Art** (`32x32` or `64x64`, `pixelArt: true`): generate crisp high-res strips first, then downsample programmatically with `pixelArt: true` so contrast-preserving sampling keeps `2x2` bright eyes and pupils sharp.
9. **Pass reference images directly to `image_generate`**:
   - Always pass the Character Sheet (and style/palette reference images, up to 14 via `inputImages`) to every per-action strip call. Never rely on text descriptions alone.
10. **Inspect the visual QA preview before wiring Go code**:
    - Always pass `outPreviewPath: "assets/hero_qa.png"` to `sprite_normalize` (which draws red foot baselines and center anchor crosshairs on every cell) and inspect it with `read_file` to verify alignment, scale continuity, eye clarity, and clean alpha before embedding.

---

## 2. Canonical pipeline (`image_generate` -> `sprite_normalize`)

```text
1. image_generate (Character Sheet: turnarounds, expressions, props, swatches; 16:9, 2K)
     -> assets/raw/hero_sheet.png
2. image_generate (Per-action strip: 4..6 poses on flat unused chroma key; inputImages: [hero_sheet.png])
     -> assets/raw/hero_idle_4x1.png   (4 cols x 1 row)
     -> assets/raw/hero_run_6x1.png    (6 cols x 1 row)
     -> assets/raw/hero_attack_5x1.png (5 cols x 1 row)
3. sprite_normalize (inputs manifest + chromaKey + ground: true + center: true)
     -> internal/assets/hero.png + internal/assets/hero.json (standard Aseprite JSON) + assets/raw/hero_qa.png
```

### Example `sprite_normalize` call (heterogeneous strip stitching)

```json
{
  "inputs": [
    { "path": "assets/raw/hero_idle_4x1.png", "cols": 4, "rows": 1, "tag": "idle", "durationMs": 140 },
    { "path": "assets/raw/hero_run_6x1.png", "cols": 6, "rows": 1, "tag": "run", "durationMs": 90 },
    { "path": "assets/raw/hero_attack_5x1.png", "cols": 5, "rows": 1, "tag": "attack", "durationMs": 75 }
  ],
  "frameWidth": 256,
  "frameHeight": 256,
  "chromaKey": "#FF00FF",
  "center": true,
  "ground": true,
  "pad": 2,
  "outPngPath": "internal/assets/hero.png",
  "outJsonPath": "internal/assets/hero.json",
  "outPreviewPath": "assets/raw/hero_qa.png"
}
```

- Output JSON uses standard Aseprite `meta.frameTags` (`name`, `from`, `to`, `direction`), compatible with both `goaseprite` and the zero-dependency `AnimationController` in `ebitengineer`.
- Add `"pixelArt": true` with `"frameWidth": 64, "frameHeight": 64` (or `32x32`) when targeting crisp retro pixel art.

---

## 3. Nano Banana (`image_generate`) model & parameter quick reference

| Model Alias | `resolution` Values | `aspectRatio` Support | Best Use |
| :--- | :--- | :--- | :--- |
| **`nano-banana-2.1`** *(default)* | `1K`, `2K`, `4K` | All 14 (`1:1`, `16:9`, `4:1`, `8:1`, etc.) | Character Sheets, per-action strips, parallax layers, style consistency (`thinkingLevel: "medium"` supported). |
| **`nano-banana-2`** | `512px`, `1K`, `2K`, `4K` | All 14 | Fast `512px` iteration drafts and sprite strip prototyping. |
| **`nano-banana-2-lite`** | `1K` only | All 14 | Rapid low-cost prop/icon concepts (no search grounding). |
| **`nano-banana-pro`** | `1K`, `2K`, `4K` | Standard 10 (no `4:1`/`8:1`) | Key art, title screens, and high-detail portraits. |

- `image_generate` automatically transcodes JPEG/WebP API responses to real PNG when `outPath` ends in `.png`.
- Credentials come strictly from the host environment (`GEMINI_API_KEY` or gcloud ADC / Vertex AI). Never attempt workarounds if auth fails; report the error immediately.

---

## 4. Backgrounds, contrast hierarchy, parallax, and animated water

- **Keep backgrounds calm and lower contrast**: High-contrast clutter behind characters or HUD text destroys readability. Use airy sky gradients, soft clouds, and desaturated mid-ground silhouettes so saturated foreground characters and projectiles pop immediately.
- **Multi-plane alpha parallax**: Generate separate seamless horizontal layers (`sky.png`, `far.png`, `mid.png`, `fg.png`) on a flat unused chroma key and strip backgrounds with `sprite_normalize` (`cols: 1, rows: 1, ground: false, center: false`). Scroll each plane at staggered speeds (`0.1x`, `0.3x`, `0.6x`, `1.0x`) in Ebitengine.
- **Varied ground tiles**: Author multi-tile terrain sets (overhanging grass, rock strata, cracked stone, moss accents) rather than repeating one flat tile.
- **Animated water and props**: Generate a staggered 4-frame horizontal strip (`cols: 4, rows: 1`) with misaligned highlights/foam so water and torches loop organically at `8` to `10` ticks per frame without tiling seams.

---

## 5. Procedural `.sprite` DSL (`sprite_compile`)

Use `sprite_compile` for deterministic pixel-art tilesets, UI 9-slice panels, projectiles, pickups, and sheet slicing:

- Author `.sprite` scripts using 4-step material ramps (`ramp`), SDF primitives, and frame tags (`tag idle frames=0..3 loop=forward`).
- `sprite_compile` validates QA metrics before writing outputs (failing fast without writing broken files) and rejects out-of-range frame tags.
- Full DSL grammar and binary `.aseprite` details:
  - [`references/dsl-reference.md`](references/dsl-reference.md)
  - [`references/aseprite_format.md`](references/aseprite_format.md)

---

## 6. Common failure modes and prevention

| Failure Mode | Root Cause | Prevention |
| :--- | :--- | :--- |
| **Transparent holes in eyes or armor** | Chroma-key hue matches character colors (e.g. `#00FF00` on green eyes). | Pick a strictly unused chroma hue (`#FF00FF`, `#0000FF`, `#FF6600`) and pass `chromaKey` explicitly. |
| **Character shrinks or grows between actions** | Normalizing `idle`, `run`, and `attack` in separate `sprite_normalize` calls. | Pass all per-action strips in one `inputs: [...]` manifest call so one `uniformScale` is shared. |
| **Character lurches backward when swinging a weapon** | Centering frames by full bounding box instead of torso mass. | Use `sprite_normalize` (`center: true`), which anchors X to core torso mass (20%..80% height band). |
| **Floating feet on jump/fall poses** | Baking vertical air under airborne sprites instead of letting physics drive Y. | Ground all poses cleanly (`ground: true`) and let Ebitengine physics own vertical arc displacement. |
| **Muddy eyes at 32x32 or 64x64** | Standard box downsampling crushes small bright eyes into dark outlines. | Pass `pixelArt: true` to enable contrast-preserving downsampling and inspect `outPreviewPath`. |
