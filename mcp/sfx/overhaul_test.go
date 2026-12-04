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

package sfx

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestPSGNoiseSetsLFSRType(t *testing.T) {
	score, err := ParseDSL(`
title "PSG Hit"
inst hit wave=psg_noise freq=800Hz->200Hz vol=0.5 adsr=0.002,0.08,0,0.02
track t hit: C4:0.12s
`)
	if err != nil {
		t.Fatalf("ParseDSL failed: %v", err)
	}
	inst, ok := score.Instruments["hit"]
	if !ok {
		t.Fatal("missing hit instrument")
	}
	if inst.NoiseType != "psg" {
		t.Fatalf("expected NoiseType='psg' for wave=psg_noise, got %q", inst.NoiseType)
	}
}

func TestModIndexSweepToZeroPreserved(t *testing.T) {
	dsl := `
title "FM Bell"
inst bell wave=fm mod_ratio=2.0 mod_index=4->0 vol=0.5 adsr=0.002,0.15,0,0.03
track t bell: C5:0.2s
`
	score, err := ParseDSL(dsl)
	if err != nil {
		t.Fatalf("ParseDSL failed: %v", err)
	}
	inst := score.Instruments["bell"]
	if !inst.HasModIndexSweep || inst.ModIndexStart != 4.0 || inst.ModIndexEnd != 0.0 {
		t.Fatalf("expected ModIndex sweep 4->0 preserved, got %+v", inst)
	}
	rep := Synthesize(SynthesizeOptions{DSL: dsl})
	if !rep.Passed {
		t.Fatalf("expected FM sweep cue to pass, got issues: %v", rep.Issues)
	}
}

func TestMultiCueBatchExport(t *testing.T) {
	outDir := filepath.Join(t.TempDir(), "sfx_bank")
	dsl := `
sfx "coin" {
  title "Coin Pickup"
  step wave=square freq=988Hz->1319Hz dur=0.12s vol=0.45 adsr=0.002,0.09,0,0.02
}
sfx "jump" {
  title "Jump"
  step wave=square freq=220Hz->660Hz dur=0.16s vol=0.45 adsr=0.002,0.12,0,0.02
}
`
	rep := Synthesize(SynthesizeOptions{
		DSL:    dsl,
		OutDir: outDir,
	})
	if !rep.Passed {
		t.Fatalf("expected multi-cue batch to pass, got issues: %v (err=%s)", rep.Issues, rep.Error)
	}
	if len(rep.Cues) != 2 {
		t.Fatalf("expected 2 cues, got %d", len(rep.Cues))
	}
	for _, name := range []string{"coin.wav", "jump.wav"} {
		st, err := os.Stat(filepath.Join(outDir, name))
		if err != nil || st.Size() <= 44 {
			t.Fatalf("expected non-empty WAV %q, err=%v", name, err)
		}
	}
}

func TestSFXSyntaxErrorDoesNotLeakToken(t *testing.T) {
	_, err := ParseDSL("PRIVATE_SECRET_LINE_999\n")
	if err == nil {
		t.Fatal("expected syntax error")
	}
	if strings.Contains(err.Error(), "PRIVATE_SECRET_LINE_999") {
		t.Fatalf("syntax error leaked raw file token: %v", err)
	}
}
