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

package sprite

import (
	"encoding/json"
	"image"
	"image/color"
	"image/png"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func savePNG(t *testing.T, path string, img image.Image) {
	t.Helper()
	f, err := os.Create(path)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = f.Close() }()
	if err := png.Encode(f, img); err != nil {
		t.Fatal(err)
	}
}

func makeGreenKeyStrip(cols, cellW, cellH int, withGreenEye bool) *image.RGBA {
	w, h := cols*cellW, cellH
	img := image.NewRGBA(image.Rect(0, 0, w, h))
	bg := color.RGBA{R: 0, G: 255, B: 0, A: 255}
	for y := range h {
		for x := range w {
			img.SetRGBA(x, y, bg)
		}
	}
	body := color.RGBA{R: 60, G: 70, B: 180, A: 255}
	eye := color.RGBA{R: 20, G: 220, B: 30, A: 255}
	for c := range cols {
		x0 := c*cellW + cellW/4
		x1 := c*cellW + (3*cellW)/4
		y0 := cellH / 4
		y1 := (3 * cellH) / 4
		for y := y0; y < y1; y++ {
			for x := x0; x < x1; x++ {
				img.SetRGBA(x, y, body)
			}
		}
		if withGreenEye {
			cx := (x0 + x1) / 2
			cy := (y0 + y1) / 2
			for dy := -3; dy <= 3; dy++ {
				for dx := -3; dx <= 3; dx++ {
					img.SetRGBA(cx+dx, cy+dy, eye)
				}
			}
		}
	}
	return img
}

func TestBorderFloodFillPreservesInteriorGreenEyes(t *testing.T) {
	img := makeGreenKeyStrip(2, 64, 64, true)
	stripHighResChromaKey(img, 2, 1, 18, "#00FF00")

	// Corner must be transparent
	if a := img.RGBAAt(0, 0).A; a != 0 {
		t.Fatalf("expected exterior green corner to be transparent, got alpha=%d", a)
	}
	// Interior green eye center (x=32, y=32) must remain opaque!
	eyePx := img.RGBAAt(32, 32)
	if eyePx.A != 255 || eyePx.G < 180 {
		t.Fatalf("interior green eye was eroded by chroma-key: %+v", eyePx)
	}
}

func TestHeterogeneousStripStitchingAndStandardAsepriteJSON(t *testing.T) {
	tmp := t.TempDir()
	idlePath := filepath.Join(tmp, "idle_4x1.png")
	runPath := filepath.Join(tmp, "run_6x1.png")
	savePNG(t, idlePath, makeGreenKeyStrip(4, 128, 128, true))
	savePNG(t, runPath, makeGreenKeyStrip(6, 128, 128, false))

	outPng := filepath.Join(tmp, "master.png")
	outJson := filepath.Join(tmp, "master.json")
	rep, err := Normalize(NormalizeOptionsInput{
		Inputs: []NormalizeStripInput{
			{Path: idlePath, Cols: 4, Rows: 1, Tag: "idle", DurationMs: 120},
			{Path: runPath, Cols: 6, Rows: 1, Tag: "run", DurationMs: 90},
		},
		FrameWidth:  128,
		FrameHeight: 128,
		ChromaKey:   "#00FF00",
		Center:      true,
		Ground:      true,
		OutPngPath:  outPng,
		OutJsonPath: outJson,
	})
	if err != nil {
		t.Fatalf("Normalize strips failed: %v", err)
	}
	if rep.TotalFrames != 10 {
		t.Fatalf("expected 10 stitched frames (4 idle + 6 run), got %d", rep.TotalFrames)
	}
	if len(rep.Tags) != 2 || rep.Tags[0].Name != "idle" || rep.Tags[0].FromFrame != 0 || rep.Tags[0].ToFrame != 3 ||
		rep.Tags[1].Name != "run" || rep.Tags[1].FromFrame != 4 || rep.Tags[1].ToFrame != 9 {
		t.Fatalf("unexpected tags: %+v", rep.Tags)
	}

	rawJSON, err := os.ReadFile(outJson)
	if err != nil {
		t.Fatal(err)
	}
	var parsed map[string]any
	if err := json.Unmarshal(rawJSON, &parsed); err != nil {
		t.Fatal(err)
	}
	meta := parsed["meta"].(map[string]any)
	tags := meta["frameTags"].([]any)
	tag0 := tags[0].(map[string]any)
	if _, hasFrom := tag0["from"]; !hasFrom {
		t.Fatalf("expected standard Aseprite 'from' field in frameTags, got %+v", tag0)
	}
	if _, hasTo := tag0["to"]; !hasTo {
		t.Fatalf("expected standard Aseprite 'to' field in frameTags, got %+v", tag0)
	}
	if _, hasDir := tag0["direction"]; !hasDir {
		t.Fatalf("expected standard Aseprite 'direction' field in frameTags, got %+v", tag0)
	}
	if _, hasLegacy := tag0["fromFrame"]; hasLegacy {
		t.Fatalf("legacy 'fromFrame' field must not be emitted in Aseprite JSON: %+v", tag0)
	}
}

func TestNoBakedJumpWhitespace(t *testing.T) {
	img := makeGreenKeyStrip(4, 128, 128, false)
	cs, err := NormalizeMultiSpriteSheets([]image.Image{img}, NormalizeOptions{
		Title:        "jumper",
		FrameWidth:   128,
		FrameHeight:  128,
		GridCols:     4,
		GridRows:     1,
		ChromaKey:    "#00FF00",
		AutoCenterX:  true,
		GroundBottom: true,
		BottomPadding: 2,
		Tags: []CompiledTag{
			{Name: "jump", FromFrame: 0, ToFrame: 3, Frames: 4, DurationMs: 100, Loop: "forward"},
		},
	})
	if err != nil {
		t.Fatalf("NormalizeMultiSpriteSheets failed: %v", err)
	}
	// Every frame's bottom-most opaque pixel must rest at y = 128 - 2 - 1 = 125 (no -0.14*H baked air!)
	for i, fr := range cs.Frames {
		maxY := -1
		for y := range 128 {
			for x := range 128 {
				if fr.RGBAAt(x, y).A > 0 {
					maxY = y
				}
			}
		}
		if maxY != 125 {
			t.Fatalf("frame %d of jump tag was vertically offset to maxY=%d (want 125, zero baked jump whitespace)", i, maxY)
		}
	}
}

func TestCompileRejectsOutOfRangeTagAndPathEscape(t *testing.T) {
	tmp := t.TempDir()
	sheet := filepath.Join(tmp, "s.png")
	savePNG(t, sheet, makeGreenKeyStrip(2, 32, 32, false))

	// Out-of-range tag must error rather than silently clamp
	dsl := `
title "BadTag"
size 32x32
grid 2x1
sheet "s.png"
tag idle frames=0..9 loop=forward
`
	if _, err := Compile(CompileOptions{DSL: dsl, BaseDir: tmp}); err == nil || !strings.Contains(err.Error(), "out of bounds") {
		t.Fatalf("expected out-of-bounds tag error, got %v", err)
	}

	// gifPrefix traversal must fail
	if _, err := Compile(CompileOptions{DSL: "title \"X\"\nsize 16x16\n", GifPrefix: "../evil"}); err == nil {
		t.Fatal("expected gifPrefix traversal error")
	}
}
