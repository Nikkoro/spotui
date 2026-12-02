package transcribe

import (
	"encoding/json"
	"math"
	"os"
	"testing"
)

// TestNotesMatchBasicPitch decodes the goldens' activations and compares
// with what Basic Pitch's own note creation found in them.
func TestNotesMatchBasicPitch(t *testing.T) {
	params := map[string]NoteParams{
		"default": BasicPitchNoteParams,
		"loose":   {OnsetThreshold: 0.3, FrameThreshold: 0.2, MinFrames: 5, EnergyTol: 11, InferOnsets: true, Melodia: true},
	}
	for _, name := range []string{"chord", "sweep", "melody", "noise"} {
		note, onset, _ := golden(t, name)
		raw, err := os.ReadFile("testdata/" + name + ".notes.json")
		if err != nil {
			t.Fatal(err)
		}
		var want map[string][][4]float64
		if err := json.Unmarshal(raw, &want); err != nil {
			t.Fatal(err)
		}
		for set, p := range params {
			got := decodeNotes(note, onset, Frames, p, nil)
			w := want[set]
			if len(got) != len(w) {
				t.Errorf("%s/%s: %d notes, want %d: %v", name, set, len(got), len(w), got)
				continue
			}
			for i, n := range got {
				e := w[i]
				if n.Start != int(e[0]) || n.End != int(e[1]) || n.MIDI() != int(e[2]) || math.Abs(float64(n.Amplitude)-e[3]) > 1e-5 {
					t.Errorf("%s/%s: note %d = %+v (MIDI %d), want %v", name, set, i, n, n.MIDI(), e)
				}
			}
		}
	}
	// the melody is A4 B4 C5 E5, half a second each
	note, onset, _ := golden(t, "melody")
	var keys []int
	for _, n := range decodeNotes(note, onset, Frames, BasicPitchNoteParams, nil) {
		keys = append(keys, n.MIDI())
	}
	if len(keys) != 4 || keys[0] != 76 || keys[3] != 69 {
		t.Errorf("melody keys %v, want [76 72 71 69] (latest first)", keys)
	}
}

// A note of 7 frames (about 80 ms, a fast run's) is kept by spotui's
// defaults and dropped by Basic Pitch's (#97).
func TestShortNoteKept(t *testing.T) {
	const n, key, from, length = 60, 51, 20, 7 // C5
	note, onset := make([]float32, n*Keys), make([]float32, n*Keys)
	for f := from; f < from+length; f++ {
		note[f*Keys+key] = 0.8
	}
	onset[from*Keys+key] = 0.9
	if got := decodeNotes(note, onset, n, DefaultNoteParams, nil); len(got) != 1 || got[0].MIDI() != 72 {
		t.Errorf("defaults: %v, want the C5", got)
	}
	if got := decodeNotes(note, onset, n, BasicPitchNoteParams, nil); len(got) != 0 {
		t.Errorf("Basic Pitch's settings kept %v", got)
	}
}
