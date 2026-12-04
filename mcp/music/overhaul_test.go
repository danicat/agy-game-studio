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

package music

import (
	"path/filepath"
	"strings"
	"testing"
)

func TestIsPercussionInstrumentWordBoundary(t *testing.T) {
	if IsPercussionInstrument(Instrument{Name: "brass_bottom", WaveType: "sawtooth"}) {
		t.Fatal("brass_bottom must NOT be classified as percussion due to 'tom' substring")
	}
	if IsPercussionInstrument(Instrument{Name: "chat_lead", WaveType: "square"}) {
		t.Fatal("chat_lead must NOT be classified as percussion due to 'hat' substring")
	}
	for _, name := range []string{"low_tom", "tom_hi", "hi_hat", "open_hat", "hihat", "kick", "snare_tight"} {
		if !IsPercussionInstrument(Instrument{Name: name, WaveType: "sine"}) {
			t.Fatalf("expected %q to be classified as percussion", name)
		}
	}
}

func TestDelayAndLPFSweepModifiers(t *testing.T) {
	dsl := `
title "Echo and Sweep Test"
bpm 120
time 4/4
inst lead wave=ym2612_brass vol=0.30 pan=-0.5
inst echo wave=ym2612_brass vol=0.18 pan=0.5
pattern melody = C4:4 E4:4 G4:4 C5:4
track main lead: (melody)@lpf=0.15->0.95 | (melody)@bright=0.9->0.2
track delay_r echo: (melody)@delay=8 | (melody)@delay=16.
`
	rep := Synthesize(SynthesizeOptions{
		DSL:        dsl,
		OutWavPath: filepath.Join(t.TempDir(), "out.wav"),
	})
	if !rep.Passed {
		t.Fatalf("expected synthesis to pass, got issues: %v (err=%s)", rep.Issues, rep.Error)
	}
	if rep.DurationSec < 3.9 || rep.DurationSec > 4.1 {
		t.Fatalf("expected exact 4.0s duration with @delay preserving bar length, got %.4fs", rep.DurationSec)
	}
	// Verify @delay=8 and @delay=16. preserved actual audible notes (not shifted past bar end into silence)
	if len(rep.Tracks) != 2 || rep.Tracks[1].EventCount < 6 {
		t.Fatalf("expected delay_r track to retain audible delayed notes, got %+v", rep.Tracks)
	}
	soloDelay := Synthesize(SynthesizeOptions{
		DSL:        dsl,
		SoloTracks: []string{"delay_r"},
	})
	if soloDelay.PeakDBFS < -40.0 {
		t.Fatalf("expected audible @delay=8 / @delay=16. echo track, got peak %.2f dBFS", soloDelay.PeakDBFS)
	}
}

func TestMusicSyntaxErrorDoesNotLeakFileToken(t *testing.T) {
	_, err := ParseDSL("SECRET_TOKEN_XYZ123 foo bar\n")
	if err == nil {
		t.Fatal("expected syntax error")
	}
	if strings.Contains(err.Error(), "SECRET_TOKEN_XYZ123") {
		t.Fatalf("syntax error leaked raw file token: %v", err)
	}
}

func TestMusicPathJailAndMinConstraints(t *testing.T) {
	rep := Synthesize(SynthesizeOptions{
		DSL:        "title \"X\"\nbpm 120\ninst lead wave=sine vol=0.2\ntrack a inst=lead: C4:4 D4:4 E4:4 F4:4\n",
		OutWavPath: "/etc/evil.wav",
	})
	if rep.Passed || !strings.Contains(rep.Error, "access denied") {
		t.Fatalf("expected path jail error, got %+v", rep)
	}

	repMin := Synthesize(SynthesizeOptions{
		DSL:         "title \"Short\"\nbpm 120\ninst lead wave=sine vol=0.2\ntrack a inst=lead: C4:4 D4:4 E4:4 F4:4\n",
		MinChannels: 4,
	})
	if repMin.Passed {
		t.Fatal("expected MinChannels=4 validation to fail on 1-track score")
	}
}
