---
name: game-audio
description: >
  Unified 2D game music and sound effect pipeline for Go and Ebitengine using
  music_synthesize (.music DSL), sfx_synthesize (.sfx DSL), and music_generate
  (Google Lyria 3). Covers 8-to-10 channel arranging, declarative @delay stereo
  echoes, @lpf/@bright filter sweeps, ghost-note drum dynamics, BGM-key-matched
  multi-cue SFX banks, and 44.1 kHz stereo WAV/MP3 baking for //go:embed.
license: Apache-2.0
metadata:
  category: game-dev
  tags: "audio, music, sfx, ym2612, psg, coreaudio, lyria, dsl, wav, ebitengine"
  author: Daniela Petruzalek (daniela@danicat.dev)
  version: "0.7.1"
---

# Game Audio: Procedural BGM, Multi-Cue SFX Banks, and Lyria 3

Use this skill when composing background music, designing sound effect banks, or generating studio audio tracks for Go and Ebitengine games via the `game-studio` MCP tools (`music_synthesize`, `sfx_synthesize`, and `music_generate`).

Every tool bakes **4-byte aligned, 16-bit, 44.1 kHz stereo `.wav`** (or `.mp3` on Lyria) files ready for `//go:embed` in `internal/assets/`.

---

## 1. Choosing the right audio tool

| Need | Tool | Engine / Output | Best For |
| :--- | :--- | :--- | :--- |
| **Sample-exact looping BGM** | `music_synthesize` | YM2612 4-op FM + SN76489 PSG, or macOS CoreAudio DLS (`apple: true`) -> `.wav` | Stage loops, boss themes, menus, victory/game-over stingers with exact barline loop boundaries. |
| **Zero-latency gameplay SFX** | `sfx_synthesize` | PolyBLEP oscillators, SVF filters, LFSR `psg_noise`, 2-op FM, 18 presets -> `.wav` | Single cues or full multi-cue `sfx "<name>" { ... }` banks exported in one call (`outDir`). |
| **Studio orchestral / vocal BGM** | `music_generate` | Google Lyria 3 (`lyria-3.5` WAV/MP3, `lyria-3-pro-preview` / `lyria-3-clip-preview` MP3) | Flagship title themes, cinematic scenes, vocal songs, ambient soundtracks (note: Lyria produces full musical pieces, not sample-exact gapless loops; fade or crossfade in Ebitengine). |

---

## 2. Full 8-to-10 channel `.music` arrangement matrix

Never settle for a thin 3-track loop. Stage full 8-to-10 channel `.music` arrangements so tracks have punch, stereo width, and harmonic depth:

| Track Role | Recommended Wave / Preset | Stereo Pan | Arranging Technique |
| :--- | :--- | :--- | :--- |
| **1. Bass Engine** | `ym2612_slap_bass`, `ym2612_bass`, `bass` | `0.00` (Center) | Anchor in `C1`..`C2`; rotate root-fifth in Verse A, octave pops in A', sustained lift in Bridge, driving `:16` octaves in Chorus. |
| **2. Hero Lead** | `ym2612_brass`, `ym2612_guitar`, `ym2612_bell`, `flute` | `-0.35` (Left) | Memorable motif with `@lpf=0.25->0.95` or `@bright=0.3->1.0` sweeps and cross-bar ties (`~`). |
| **3. Polyphonic Chords** | `ym2612_epiano`, `ym2612_strings`, `organ`, `piano` | `0.00` or `+0.20` | Write true 4-note chords in one track (`[D4 F#4 A4 D5]:8@staccato R:8`). Never leave harmony monophonic. |
| **4. Koshiro Stereo Echo** | Same preset as Lead, lower `vol` | `+0.45` (Right) | Mirror the Lead pattern with declarative `@delay=8` or `@delay=16.` (preserves exact bar duration without barline drift). |
| **5. Counter-Melody** | `ym2612_flute`, `ym2612_bell`, `ym2612_epiano` | `+0.35` (Right) | Answers the Lead in call-and-response gaps; harmonizes in 3rds/6ths during choruses. |
| **6. Sparkling Arps** | `psg_arp`, `psg_square`, `harp` | `-0.45` (Left) | Driving `:16` broken chords adding upper-register motion. |
| **7. Kick & Snare Body** | `ym2612_kick`, `ym2612_snare` | `0.00` (Center) | Punchy downbeats with Beat 4 fills and `@p` ghost hits for groove. |
| **8. Toms & Crash Accents** | `ym2612_tom`, `ym2612_crash` | `-0.25` / `+0.25` | Section-transition fills and chorus downbeat crashes. |
| **9. Dedicated Hi-Hat Shimmer** | `ym2612_hat`, `ym2612_open_hat` | `+0.30` (Right) | Separate track with `@f` accents and `@p` ghost 16ths so hats breathe independently of snare hits. |

### Scene baselines & validation

Pass optional `minChannels` and `minDurationSec` directly to `music_synthesize` (which runs theory, consonance, timing drift, and PCM QA in one call and returns `isError: true` on any failure):

| Scene | Mode | Duration | BPM | Structure |
| :--- | :--- | :--- | :--- | :--- |
| **Stage / Gameplay** | Looped | `30s` to `120s` | `100` to `160` | `A -> A' -> Bridge -> Chorus` (`minChannels: 8, minDurationSec: 30`) |
| **Boss Battle** | Looped | `45s` to `90s` | `135` to `180` | Syncopated minor/Phrygian drive, aggressive FM leads, `:16` octave bass |
| **Title / Sanctuary** | Looped | `30s` to `75s` | `90` to `125` | Airy bell/epiano/flute motif, lighter percussion |
| **Victory / Game Over** | One-shot | `3s` to `12s` | `60` to `150` | Clean cadence and natural release tail (omit `minDurationSec`) |

### Declarative `@delay` and `@lpf` / `@bright` sweeps

```text
title "Skyward Stage 1"
type song
bpm 136
time 4/4

inst lead  wave=ym2612_brass  vol=0.26 pan=-0.35
inst echo  wave=ym2612_brass  vol=0.14 pan=0.45
inst chord wave=ym2612_epiano vol=0.20 pan=0.15
inst bass  wave=ym2612_slap_bass vol=0.28 pan=0.0

pattern motif = D5:8 F#5:8 A5:4 G5:8 F#5:8 E5:4
pattern chords_a = [D4 F#4 A4 D5]:8@staccato R:8 [D4 F#4 A4 D5]:8@staccato R:8 [G3 B3 D4 G4]:4 [A3 C#4 E4 A4]:4
track main_lead  lead:  (motif)@lpf=0.35->0.95 | (motif)@bright=0.95->0.50
track echo_right echo:  (motif)@delay=8        | (motif)@delay=16.
track harmony    chord: chords_a               | chords_a
```

Full `.music` grammar and arranging rules:
- [`references/dsl_spec.md`](references/dsl_spec.md)
- [`references/music_theory_and_arranging.md`](references/music_theory_and_arranging.md)

---

## 3. Key-matched multi-cue SFX banks (`sfx_synthesize`)

Tune all melodic SFX (pickups, coins, power-ups, UI confirms, fanfares) to the **tonic triad of the active BGM key** (for example `D5`, `F#5`, `A5`, `D6` for a D-major stage) so gameplay feedback harmonizes with the soundtrack.

### Batch export an entire SFX bank in one call

Wrap cues in `sfx "<name>" { ... }` blocks and pass `outDir: "internal/assets/sfx"` to `sfx_synthesize`. It validates every cue and writes `<outDir>/<name>.wav` in one round-trip:

```text
sfx "jump" {
  title "Player Jump"
  step preset=jump_arcade freq=220Hz->660Hz dur=0.15s vol=0.45
}

sfx "coin" {
  title "Coin Pickup (D Major)"
  inst chime wave=square duty=0.25 vol=0.42 adsr=0.002,0.09,0.0,0.02
  track t chime: D5:0.06s A5:0.12s
}

sfx "hit" {
  title "Impact Hit"
  inst crunch wave=psg_noise freq=900Hz->180Hz vol=0.50 adsr=0.001,0.11,0.0,0.02
  track t crunch: C4:0.14s
}

sfx "bell_powerup" {
  title "FM Powerup"
  inst bell wave=fm mod_ratio=2.0 mod_index=4->0 vol=0.45 adsr=0.002,0.18,0.0,0.04
  track t bell: D5:0.08s F#5:0.08s A5:0.08s D6:0.20s
}
```

### Built-in `.sfx` archetype presets (`preset=<name>`)

`arcade_laser`, `coin_pickup`, `engine_thruster`, `explosion_arcade`, `explosion_deep`, `footstep_stone`, `gem_shimmer`, `hit_damage`, `hit_punch`, `jump_arcade`, `jump_spring`, `plasma_gun`, `powerup_fanfare`, `shield_deflect`, `sword_clash`, `ui_confirm`, `ui_error`, `ui_select`.

Full `.sfx` grammar and acoustic QA thresholds:
- [`references/sfx_dsl.md`](references/sfx_dsl.md)

---

## 4. Studio AI music with Google Lyria 3 (`music_generate`)

Use `music_generate` when the game benefits from studio-produced vocals, acoustic ensembles, or rich cinematic textures:

| Model Alias | Output Formats | Typical Length | Notes |
| :--- | :--- | :--- | :--- |
| **`lyria-3.5`** *(default)* | `.wav` (44.1 kHz stereo PCM) or `.mp3` | Full tracks | Only model supporting `.wav` (`apiMode: "interactions"`). |
| **`lyria-3-pro-preview`** | `.mp3` only | Up to ~2 min | Rich multi-section arrangements with optional lyrics (`outLyricsPath`). |
| **`lyria-3-clip-preview`** | `.mp3` only | ~30s clips | Fast mood drafts and short cues. |

- Pass up to 10 concept-art `inputImages` to steer mood and instrumentation visually.
- Always match `outPath` extension (`.wav` or `.mp3`) to the requested `format`.
- Lyria tracks are complete musical pieces rather than sample-exact barline loops. In Ebitengine, fade out cleanly or crossfade at loop restart rather than hard-wrapping raw buffers.
- Credentials come strictly from the host environment (`GEMINI_API_KEY` or gcloud ADC / Vertex AI). Fail fast on auth errors without substituting placeholder audio.
