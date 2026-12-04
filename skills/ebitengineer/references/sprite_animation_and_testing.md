# Zero-Dependency Sprite Animation, Priority PCM Mixer, and Headless Tests

Drop-in Go implementations for the three core runtime subsystems referenced in `ebitengineer`.

---

## 1. Embedded PNG + Standard Aseprite JSON `AnimationController`

Reads the standard Aseprite JSON emitted by `sprite_normalize` and `sprite_compile` (`frames[]` + `meta.frameTags` with `from`, `to`, `direction`) with zero third-party dependencies and zero allocations inside `Draw()`.

```go
package spriteanim

import (
	"bytes"
	"encoding/json"
	"fmt"
	"image"
	_ "image/png"
	"io/fs"
	"time"

	"github.com/hajimehoshi/ebiten/v2"
)

type aseRect struct {
	X int `json:"x"`
	Y int `json:"y"`
	W int `json:"w"`
	H int `json:"h"`
}

type aseFrame struct {
	Frame    aseRect `json:"frame"`
	Duration int     `json:"duration"`
}

type aseTag struct {
	Name      string `json:"name"`
	From      int    `json:"from"`
	To        int    `json:"to"`
	Direction string `json:"direction"`
}

type aseManifest struct {
	Frames []aseFrame `json:"frames"`
	Meta   struct {
		FrameTags []aseTag `json:"frameTags"`
	} `json:"meta"`
}

type Tag struct {
	Name      string
	From      int
	To        int
	Direction string // "forward", "reverse", or "pingpong"
}

type Sheet struct {
	Frames    []*ebiten.Image
	Durations []time.Duration
	Tags      map[string]Tag
	FrameW    int
	FrameH    int
}

func LoadAsepriteSheet(fsys fs.FS, pngPath, jsonPath string) (*Sheet, error) {
	pngBytes, err := fs.ReadFile(fsys, pngPath)
	if err != nil {
		return nil, fmt.Errorf("read sprite png %q: %w", pngPath, err)
	}
	img, _, err := image.Decode(bytes.NewReader(pngBytes))
	if err != nil {
		return nil, fmt.Errorf("decode sprite png %q: %w", pngPath, err)
	}
	atlas := ebiten.NewImageFromImage(img)

	jsonBytes, err := fs.ReadFile(fsys, jsonPath)
	if err != nil {
		return nil, fmt.Errorf("read sprite json %q: %w", jsonPath, err)
	}
	var man aseManifest
	if err := json.Unmarshal(jsonBytes, &man); err != nil {
		return nil, fmt.Errorf("unmarshal sprite json %q: %w", jsonPath, err)
	}
	if len(man.Frames) == 0 {
		return nil, fmt.Errorf("sprite json %q contains 0 frames", jsonPath)
	}

	frames := make([]*ebiten.Image, len(man.Frames))
	durations := make([]time.Duration, len(man.Frames))
	for i, f := range man.Frames {
		rect := image.Rect(f.Frame.X, f.Frame.Y, f.Frame.X+f.Frame.W, f.Frame.Y+f.Frame.H)
		frames[i] = atlas.SubImage(rect).(*ebiten.Image)
		ms := f.Duration
		if ms <= 0 {
			ms = 100
		}
		durations[i] = time.Duration(ms) * time.Millisecond
	}

	tags := make(map[string]Tag, len(man.Meta.FrameTags))
	for _, t := range man.Meta.FrameTags {
		if t.From < 0 || t.To < t.From || t.To >= len(frames) {
			return nil, fmt.Errorf("tag %q range [%d..%d] out of bounds (frames=%d)", t.Name, t.From, t.To, len(frames))
		}
		dir := t.Direction
		if dir == "" {
			dir = "forward"
		}
		tags[t.Name] = Tag{Name: t.Name, From: t.From, To: t.To, Direction: dir}
	}

	return &Sheet{
		Frames:    frames,
		Durations: durations,
		Tags:      tags,
		FrameW:    man.Frames[0].Frame.W,
		FrameH:    man.Frames[0].Frame.H,
	}, nil
}

type AnimationController struct {
	sheet   *Sheet
	tag     Tag
	hasTag  bool
	frame   int
	stepDir int
	elapsed time.Duration
	drawOp  ebiten.DrawImageOptions // pre-allocated for zero-alloc Draw()
}

func NewAnimationController(sheet *Sheet) (*AnimationController, error) {
	if sheet == nil || len(sheet.Frames) == 0 {
		return nil, fmt.Errorf("animation controller requires non-empty sheet")
	}
	return &AnimationController{sheet: sheet, stepDir: 1}, nil
}

func (c *AnimationController) Play(tagName string) error {
	if c.hasTag && c.tag.Name == tagName {
		return nil
	}
	t, ok := c.sheet.Tags[tagName]
	if !ok {
		return fmt.Errorf("unknown animation tag %q", tagName)
	}
	c.tag = t
	c.hasTag = true
	c.elapsed = 0
	if t.Direction == "reverse" {
		c.frame = t.To
		c.stepDir = -1
	} else {
		c.frame = t.From
		c.stepDir = 1
	}
	return nil
}

func (c *AnimationController) Update(dt float64) {
	if !c.hasTag || c.tag.From == c.tag.To {
		return
	}
	c.elapsed += time.Duration(dt * float64(time.Second))
	for c.elapsed >= c.sheet.Durations[c.frame] {
		c.elapsed -= c.sheet.Durations[c.frame]
		switch c.tag.Direction {
		case "reverse":
			c.frame--
			if c.frame < c.tag.From {
				c.frame = c.tag.To
			}
		case "pingpong":
			c.frame += c.stepDir
			if c.frame >= c.tag.To {
				c.frame = c.tag.To
				c.stepDir = -1
			} else if c.frame <= c.tag.From {
				c.frame = c.tag.From
				c.stepDir = 1
			}
		default:
			c.frame++
			if c.frame > c.tag.To {
				c.frame = c.tag.From
			}
		}
	}
}

// Draw renders the active frame anchored at bottom-center (x, y) with zero heap allocations.
func (c *AnimationController) Draw(screen *ebiten.Image, x, y, scale float64, flipX bool, filter ebiten.Filter) {
	if len(c.sheet.Frames) == 0 {
		return
	}
	img := c.sheet.Frames[c.frame]
	w := float64(c.sheet.FrameW)
	h := float64(c.sheet.FrameH)

	c.drawOp.GeoM.Reset()
	c.drawOp.GeoM.Translate(-w*0.5, -h)
	sx := scale
	if flipX {
		sx = -scale
	}
	c.drawOp.GeoM.Scale(sx, scale)
	c.drawOp.GeoM.Translate(x, y)
	c.drawOp.Filter = filter
	screen.DrawImage(img, &c.drawOp)
}
```

---

## 2. Priority & Voice-Capped 4-Byte PCM Audio Mixer

```go
package gameaudio

import (
	"bytes"
	"fmt"
	"io"
	"io/fs"
	"time"

	"github.com/hajimehoshi/ebiten/v2/audio"
	"github.com/hajimehoshi/ebiten/v2/audio/wav"
)

const SampleRate = 44100

type Cue struct {
	PCM      []byte
	Priority int           // 1 (low) .. 10 (high)
	Cooldown time.Duration // e.g. 50ms
	Volume   float64
	lastPlay time.Time
}

type activeVoice struct {
	player   *audio.Player
	priority int
}

type Mixer struct {
	ctx       *audio.Context
	cues      map[string]*Cue
	voices    []activeVoice
	maxVoices int
}

func NewMixer(ctx *audio.Context, maxVoices int) *Mixer {
	if maxVoices <= 0 {
		maxVoices = 8
	}
	return &Mixer{
		ctx:       ctx,
		cues:      make(map[string]*Cue),
		voices:    make([]activeVoice, 0, maxVoices),
		maxVoices: maxVoices,
	}
}

func (m *Mixer) LoadWAVCue(fsys fs.FS, name, path string, priority int, cooldown time.Duration, vol float64) error {
	raw, err := fs.ReadFile(fsys, path)
	if err != nil {
		return fmt.Errorf("read wav %q: %w", path, err)
	}
	stream, err := wav.DecodeWithSampleRate(SampleRate, bytes.NewReader(raw))
	if err != nil {
		return fmt.Errorf("decode wav %q: %w", path, err)
	}
	pcm, err := io.ReadAll(stream)
	if err != nil {
		return fmt.Errorf("read decoded pcm %q: %w", path, err)
	}
	pcm = pcm[:len(pcm)&^3] // enforce 4-byte 16-bit stereo frame alignment
	if len(pcm) == 0 {
		return fmt.Errorf("wav %q decoded to 0 PCM bytes", path)
	}
	m.cues[name] = &Cue{
		PCM:      pcm,
		Priority: priority,
		Cooldown: cooldown,
		Volume:   vol,
	}
	return nil
}

func (m *Mixer) Play(name string, now time.Time) {
	cue, ok := m.cues[name]
	if !ok {
		return
	}
	if cue.Cooldown > 0 && now.Sub(cue.lastPlay) < cue.Cooldown {
		return
	}
	// Prune finished voices
	alive := m.voices[:0]
	for _, v := range m.voices {
		if v.player.IsPlaying() {
			alive = append(alive, v)
		}
	}
	m.voices = alive

	// Voice-cap with priority stealing
	if len(m.voices) >= m.maxVoices {
		lowIdx := 0
		for i := 1; i < len(m.voices); i++ {
			if m.voices[i].priority < m.voices[lowIdx].priority {
				lowIdx = i
			}
		}
		if cue.Priority < m.voices[lowIdx].priority {
			return // drop lower-priority cue
		}
		m.voices[lowIdx].player.Pause()
		m.voices = append(m.voices[:lowIdx], m.voices[lowIdx+1:]...)
	}

	p := m.ctx.NewPlayerFromBytes(cue.PCM)
	p.SetVolume(cue.Volume)
	p.Play()
	cue.lastPlay = now
	m.voices = append(m.voices, activeVoice{player: p, priority: cue.Priority})
}
```

---

## 3. Decoupled `InputSnapshot` + Headless 600-Frame Progression Test

Keep `internal/sim` free of `ebiten` imports so `go test -race ./...` verifies 10 seconds of gameplay headlessly before opening `open_playtest`:

```go
package sim_test

import (
	"testing"

	"example.com/mygame/internal/sim"
)

func TestGameplayProgression600Frames(t *testing.T) {
	const dt = 1.0 / 60.0
	world := sim.NewWorld(42) // deterministic seed

	if world.State != sim.StateTitle {
		t.Fatalf("expected initial StateTitle, got %v", world.State)
	}

	// Frame 0: press confirm to start run
	world.Step(sim.InputSnapshot{ConfirmJustPressed: true}, dt)
	if world.State != sim.StatePlaying {
		t.Fatalf("expected transition to StatePlaying, got %v", world.State)
	}

	// Simulate 600 frames (10 seconds at 60 TPS) with scripted movement and actions
	for frame := 0; frame < 600; frame++ {
		in := sim.InputSnapshot{
			MoveX:             1.0,
			JumpJustPressed:   frame%90 == 10,
			AttackJustPressed: frame%30 == 5,
		}
		world.Step(in, dt)
	}

	if world.Tick != 601 {
		t.Fatalf("expected 601 ticks elapsed, got %d", world.Tick)
	}
	if world.Player.X <= 0 {
		t.Fatalf("expected player to advance rightward, got X=%.2f", world.Player.X)
	}
	if world.SpawnedEnemies == 0 {
		t.Fatal("expected enemy spawner to emit at least 1 enemy within 600 frames")
	}
}
```
