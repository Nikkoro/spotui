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
		"default": DefaultNoteParams,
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
	for _, n := range decodeNotes(note, onset, Frames, DefaultNoteParams, nil) {
		keys = append(keys, n.MIDI())
	}
	if len(keys) != 4 || keys[0] != 76 || keys[3] != 69 {
		t.Errorf("melody keys %v, want [76 72 71 69] (latest first)", keys)
	}
}
