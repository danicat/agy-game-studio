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
	"fmt"
	"math"
	"os"
	"path/filepath"
	"strings"

	"github.com/danicat/agy-game-studio/mcp/pathjail"
)

// TrackMetadata describes a single polyphonic track in an SFX Score for the Sound Studio UI.
type TrackMetadata struct {
	Name        string  `json:"name"`
	DefaultInst string  `json:"defaultInst"`
	WaveType    string  `json:"waveType"`
	Volume      float64 `json:"volume"`
	Pan         float64 `json:"pan"`
	EventCount  int     `json:"eventCount"`
}

// CueSummary is the non-recursive per-cue QA summary emitted inside a multi-cue SynthReport.
type CueSummary struct {
	Passed        bool     `json:"passed"`
	Error         string   `json:"error,omitempty"`
	Title         string   `json:"title"`
	DurationSec   float64  `json:"durationSec"`
	PeakDBFS      float64  `json:"peakDBFS"`
	RMSDBFS       float64  `json:"rmsDBFS"`
	BoundaryClean bool     `json:"boundaryClean"`
	Issues        []string `json:"issues"`
	WavPath       string   `json:"wavPath,omitempty"`
}

// SynthReport is the structured result returned by Synthesize.
type SynthReport struct {
	Passed           bool            `json:"passed"`
	Error            string          `json:"error,omitempty"`
	Title            string          `json:"title"`
	Type             string          `json:"type"`
	BPM              float64         `json:"bpm"`
	DurationSec      float64         `json:"durationSec"`
	PeakLeftDBFS     float64         `json:"peakLeftDBFS"`
	PeakRightDBFS    float64         `json:"peakRightDBFS"`
	PeakDBFS         float64         `json:"peakDBFS"`
	RMSLeftDBFS      float64         `json:"rmsLeftDBFS"`
	RMSRightDBFS     float64         `json:"rmsRightDBFS"`
	RMSDBFS          float64         `json:"rmsDBFS"`
	DCOffset         float64         `json:"dcOffset"`
	DCOffsetL        float64         `json:"dcOffsetL"`
	DCOffsetR        float64         `json:"dcOffsetR"`
	LowFreqEnergyPct float64         `json:"lowFreqEnergyPct"`
	BoundaryClean    bool            `json:"boundaryClean"`
	Issues           []string        `json:"issues"`
	Tracks           []TrackMetadata `json:"tracks"`
	WavPath          string          `json:"wavPath,omitempty"`
	Cues             []CueSummary    `json:"cues,omitempty"`
}

// PresetInfo describes one built-in SFX archetype preset.
type PresetInfo struct {
	Name       string  `json:"name"`
	Wave       string  `json:"wave"`
	StartFreq  float64 `json:"startFreq"`
	EndFreq    float64 `json:"endFreq"`
	PitchCurve string  `json:"pitchCurve"`
	DutyStart  float64 `json:"dutyStart"`
	DutyEnd    float64 `json:"dutyEnd"`
	LPFStart   float64 `json:"lpfStart"`
	LPFEnd     float64 `json:"lpfEnd"`
	HPFStart   float64 `json:"hpfStart"`
	HPFEnd     float64 `json:"hpfEnd"`
	Q          float64 `json:"q"`
	Attack     float64 `json:"attack"`
	Decay      float64 `json:"decay"`
	Sustain    float64 `json:"sustain"`
	Release    float64 `json:"release"`
	Volume     float64 `json:"volume"`
}

// SynthesizeOptions configures headless .sfx DSL synthesis.
type SynthesizeOptions struct {
	DSL        string
	FilePath   string
	BaseDir    string
	OutWavPath string
	OutDir     string
}

func safeDBFS(amp float64) float64 {
	if amp <= 1e-6 || math.IsNaN(amp) || math.IsInf(amp, 0) {
		return -120.0
	}
	return math.Round(20.0*math.Log10(amp)*100.0) / 100.0
}

func safeRound(val float64, decimals int) float64 {
	if math.IsNaN(val) || math.IsInf(val, 0) {
		return 0.0
	}
	pow := math.Pow(10, float64(decimals))
	return math.Round(val*pow) / pow
}

func synthErrorReport(err error) SynthReport {
	msg := "unknown error"
	if err != nil {
		msg = err.Error()
	}
	return SynthReport{
		Passed: false,
		Error:  msg,
		Issues: []string{msg},
		Tracks: []TrackMetadata{},
	}
}

func extractTrackMetadata(score *Score) []TrackMetadata {
	if score == nil || len(score.Tracks) == 0 {
		return []TrackMetadata{}
	}
	tracks := make([]TrackMetadata, 0, len(score.Tracks))
	for _, tr := range score.Tracks {
		meta := TrackMetadata{
			Name:        tr.Name,
			DefaultInst: tr.DefaultInst,
			WaveType:    "sine",
			Volume:      0.2,
			Pan:         0.0,
			EventCount:  len(tr.Events),
		}
		if tr.DefaultInst != "" {
			if inst, ok := score.Instruments[tr.DefaultInst]; ok {
				meta.WaveType = inst.WaveType
				meta.Volume = safeRound(inst.Volume, 4)
				meta.Pan = safeRound(inst.Pan, 4)
			}
		} else {
			for _, ev := range tr.Events {
				if !ev.IsRest && ev.Inst.WaveType != "" {
					if meta.DefaultInst == "" {
						meta.DefaultInst = ev.Inst.Name
					}
					meta.WaveType = ev.Inst.WaveType
					meta.Volume = safeRound(ev.Inst.Volume, 4)
					meta.Pan = safeRound(ev.Inst.Pan, 4)
					break
				}
			}
		}
		tracks = append(tracks, meta)
	}
	return tracks
}

type sfxCueBlock struct {
	name string
	dsl  string
}

// splitMultiCueSFX detects multi-cue `sfx "<name>" { ... }` blocks.
// Returns (cues, true, nil) when at least one cue block is present, or (nil, false, nil) for single-cue scripts.
func splitMultiCueSFX(dslText string) ([]sfxCueBlock, bool, error) {
	lines := strings.Split(dslText, "\n")
	var sharedHeader []string
	var cues []sfxCueBlock

	inCue := false
	cueName := ""
	var cueLines []string
	braceDepth := 0

	for idx, raw := range lines {
		lineNum := idx + 1
		cleaned := stripDSLComment(raw)
		trimmed := strings.TrimSpace(cleaned)
		if !inCue {
			if trimmed == "" {
				continue
			}
			lower := strings.ToLower(trimmed)
			if strings.HasPrefix(lower, "sfx ") || strings.HasPrefix(lower, "sfx\t") {
				rest := strings.TrimSpace(trimmed[3:])
				openIdx := strings.IndexByte(rest, '{')
				if openIdx < 0 {
					return nil, true, fmt.Errorf("line %d: sfx block must open with '{'", lineNum)
				}
				nameRaw := strings.TrimSpace(rest[:openIdx])
				name := unquoteDSLString(nameRaw)
				if name == "" {
					return nil, true, fmt.Errorf("line %d: sfx block requires a non-empty cue name", lineNum)
				}
				safeName, err := pathjail.SafeFilenamePrefix(name)
				if err != nil {
					return nil, true, fmt.Errorf("line %d: invalid sfx cue name %q: %w", lineNum, name, err)
				}
				inCue = true
				cueName = safeName
				cueLines = nil
				braceDepth = 1
				afterOpen := strings.TrimSpace(rest[openIdx+1:])
				if afterOpen != "" {
					if closeIdx := strings.IndexByte(afterOpen, '}'); closeIdx >= 0 {
						beforeClose := strings.TrimSpace(afterOpen[:closeIdx])
						if beforeClose != "" {
							cueLines = append(cueLines, beforeClose)
						}
						inCue = false
						braceDepth = 0
						fullDSL := strings.Join(append(append([]string{}, sharedHeader...), cueLines...), "\n")
						cues = append(cues, sfxCueBlock{name: cueName, dsl: fullDSL})
					} else {
						cueLines = append(cueLines, afterOpen)
					}
				}
				continue
			}
			sharedHeader = append(sharedHeader, raw)
			continue
		}

		// Inside a cue block
		if closeIdx := strings.IndexByte(cleaned, '}'); closeIdx >= 0 {
			beforeClose := strings.TrimSpace(cleaned[:closeIdx])
			if beforeClose != "" {
				cueLines = append(cueLines, beforeClose)
			}
			braceDepth--
			if braceDepth == 0 {
				inCue = false
				fullDSL := strings.Join(append(append([]string{}, sharedHeader...), cueLines...), "\n")
				cues = append(cues, sfxCueBlock{name: cueName, dsl: fullDSL})
			}
			continue
		}
		cueLines = append(cueLines, raw)
	}

	if inCue {
		return nil, true, fmt.Errorf("unterminated sfx %q block (missing closing '}')", cueName)
	}
	if len(cues) == 0 {
		return nil, false, nil
	}
	return cues, true, nil
}

// Synthesize parses, synthesizes, and validates a .sfx DSL cue (or multi-cue `sfx "<name>" { ... }` bank),
// optionally writing WAV file(s) inside allowed workspace directories.
func Synthesize(opts SynthesizeOptions) SynthReport {
	var rawDSL string
	if strings.TrimSpace(opts.DSL) != "" {
		rawDSL = opts.DSL
	} else if strings.TrimSpace(opts.FilePath) != "" {
		safeIn, err := pathjail.ValidatePath(opts.FilePath, opts.BaseDir)
		if err != nil {
			return synthErrorReport(fmt.Errorf("filePath %q: %w", opts.FilePath, err))
		}
		b, err := os.ReadFile(safeIn)
		if err != nil {
			return synthErrorReport(fmt.Errorf("read SFX DSL file %q: %w", safeIn, err))
		}
		rawDSL = string(b)
	} else {
		return synthErrorReport(fmt.Errorf("missing DSL text or filePath"))
	}

	if cues, isBatch, err := splitMultiCueSFX(rawDSL); err != nil {
		return synthErrorReport(err)
	} else if isBatch {
		var safeOutDir string
		if strings.TrimSpace(opts.OutDir) != "" {
			d, err := pathjail.ValidatePath(opts.OutDir, opts.BaseDir)
			if err != nil {
				return synthErrorReport(fmt.Errorf("outDir %q: %w", opts.OutDir, err))
			}
			if err := os.MkdirAll(d, 0o755); err != nil {
				return synthErrorReport(fmt.Errorf("create outDir %q: %w", d, err))
			}
			safeOutDir = d
		}
		reports := make([]CueSummary, 0, len(cues))
		allPassed := true
		var allIssues []string
		var totalDur float64
		maxPeak := -120.0
		maxRMS := -120.0
		for _, cue := range cues {
			outPath := ""
			if safeOutDir != "" {
				outPath = filepath.Join(safeOutDir, cue.name+".wav")
			}
			sub := Synthesize(SynthesizeOptions{
				DSL:        cue.dsl,
				BaseDir:    opts.BaseDir,
				OutWavPath: outPath,
			})
			title := sub.Title
			if title == "" || title == "Untitled" {
				title = cue.name
			}
			if !sub.Passed {
				allPassed = false
				for _, iss := range sub.Issues {
					allIssues = append(allIssues, fmt.Sprintf("[%s] %s", cue.name, iss))
				}
			}
			totalDur += sub.DurationSec
			if sub.PeakDBFS > maxPeak {
				maxPeak = sub.PeakDBFS
			}
			if sub.RMSDBFS > maxRMS {
				maxRMS = sub.RMSDBFS
			}
			reports = append(reports, CueSummary{
				Passed:        sub.Passed,
				Error:         sub.Error,
				Title:         title,
				DurationSec:   sub.DurationSec,
				PeakDBFS:      sub.PeakDBFS,
				RMSDBFS:       sub.RMSDBFS,
				BoundaryClean: sub.BoundaryClean,
				Issues:        sub.Issues,
				WavPath:       sub.WavPath,
			})
		}
		if allIssues == nil {
			allIssues = []string{}
		}
		return SynthReport{
			Passed:        allPassed,
			Title:         fmt.Sprintf("SFX Bank (%d cues)", len(reports)),
			Type:          "sfx",
			DurationSec:   safeRound(totalDur, 4),
			PeakDBFS:      safeRound(maxPeak, 2),
			RMSDBFS:       safeRound(maxRMS, 2),
			BoundaryClean: allPassed,
			Issues:        allIssues,
			Tracks:        []TrackMetadata{},
			Cues:          reports,
		}
	}

	var safeOutWav string
	if strings.TrimSpace(opts.OutWavPath) != "" {
		p, err := pathjail.ValidatePath(opts.OutWavPath, opts.BaseDir)
		if err != nil {
			return synthErrorReport(fmt.Errorf("outWavPath %q: %w", opts.OutWavPath, err))
		}
		safeOutWav = p
	}

	score, err := ParseDSL(rawDSL)
	if err != nil {
		return synthErrorReport(err)
	}

	issues := []string{}
	if err := ValidateScore(score); err != nil {
		issues = append(issues, err.Error())
	}

	pcm, err := SynthesizeScore(score)
	if err != nil {
		return synthErrorReport(err)
	}
	pcm = pcm[:len(pcm)&^3]

	if safeOutWav != "" {
		if err := os.MkdirAll(filepath.Dir(safeOutWav), 0o755); err != nil {
			return synthErrorReport(fmt.Errorf("create WAV directory: %w", err))
		}
		if err := ExportWAV(safeOutWav, pcm); err != nil {
			return synthErrorReport(fmt.Errorf("export WAV: %w", err))
		}
	}

	valRep, _ := ValidateProductionSFX(pcm)
	if len(valRep.Issues) > 0 {
		issues = append(issues, valRep.Issues...)
	}

	alignedLen := len(pcm) &^ 3
	var lpState, sumSqLow, sumSqMono float64
	const lpAlpha = 0.035
	for i := 0; i < alignedLen; i += 4 {
		sL := float64(int16(uint16(pcm[i])|(uint16(pcm[i+1])<<8))) / 32768.0
		sR := float64(int16(uint16(pcm[i+2])|(uint16(pcm[i+3])<<8))) / 32768.0
		mono := (sL + sR) * 0.5
		lpState += lpAlpha * (mono - lpState)
		sumSqLow += lpState * lpState
		sumSqMono += mono * mono
	}
	lowFreqEnergyPct := 0.0
	if sumSqMono > 1e-12 {
		lowFreqEnergyPct = (sumSqLow / sumSqMono) * 100.0
	}

	boundaryClean := math.Abs(float64(valRep.StartSampleLeft)) <= 300 &&
		math.Abs(float64(valRep.StartSampleRight)) <= 300 &&
		math.Abs(float64(valRep.EndSampleLeft)) <= 300 &&
		math.Abs(float64(valRep.EndSampleRight)) <= 300

	return SynthReport{
		Passed:           len(issues) == 0 && valRep.Passed,
		Title:            score.Title,
		Type:             score.Type,
		BPM:              safeRound(score.BPM, 2),
		DurationSec:      safeRound(valRep.DurationSec, 4),
		PeakLeftDBFS:     safeDBFS(valRep.PeakLeft),
		PeakRightDBFS:    safeDBFS(valRep.PeakRight),
		PeakDBFS:         safeRound(valRep.PeakDBFS, 2),
		RMSLeftDBFS:      safeDBFS(valRep.RMSLeft),
		RMSRightDBFS:     safeDBFS(valRep.RMSRight),
		RMSDBFS:          safeRound(valRep.RMSDBFS, 2),
		DCOffset:         safeRound((valRep.DCOffsetLeft+valRep.DCOffsetRight)/2.0, 5),
		DCOffsetL:        safeRound(valRep.DCOffsetLeft, 5),
		DCOffsetR:        safeRound(valRep.DCOffsetRight, 5),
		LowFreqEnergyPct: safeRound(lowFreqEnergyPct, 2),
		BoundaryClean:    boundaryClean,
		Issues:           issues,
		Tracks:           extractTrackMetadata(score),
		WavPath:          safeOutWav,
	}
}

// BuildPresetsCatalog returns all 18 built-in SFX archetype presets.
func BuildPresetsCatalog() []PresetInfo {
	names := ListSFXPresets()
	out := make([]PresetInfo, 0, len(names))
	for _, name := range names {
		p, ok := GetSFXPreset(name)
		if !ok {
			continue
		}
		curve := p.PitchCurve
		if curve == "" {
			curve = "exp"
		}
		q := p.ResonanceQ
		if q <= 0 {
			q = 0.707
		}
		dutyStart := p.DutyStart
		dutyEnd := p.DutyEnd
		if dutyStart <= 0 && p.DutyCycle > 0 {
			dutyStart = p.DutyCycle
		}
		if dutyEnd <= 0 && dutyStart > 0 {
			dutyEnd = dutyStart
		}
		out = append(out, PresetInfo{
			Name:       name,
			Wave:       p.WaveType,
			StartFreq:  safeRound(p.DefaultStartFreq, 2),
			EndFreq:    safeRound(p.DefaultEndFreq, 2),
			PitchCurve: curve,
			DutyStart:  safeRound(dutyStart, 3),
			DutyEnd:    safeRound(dutyEnd, 3),
			LPFStart:   safeRound(p.LPFStart, 2),
			LPFEnd:     safeRound(p.LPFEnd, 2),
			HPFStart:   safeRound(p.HPFStart, 2),
			HPFEnd:     safeRound(p.HPFEnd, 2),
			Q:          safeRound(q, 3),
			Attack:     safeRound(p.Attack, 4),
			Decay:      safeRound(p.Decay, 4),
			Sustain:    safeRound(p.Sustain, 4),
			Release:    safeRound(p.Release, 4),
			Volume:     safeRound(p.Volume, 4),
		})
	}
	return out
}
