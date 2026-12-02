package transcribe

import (
	"context"
	"io"
	"math"
	"testing"
	"time"
)

// sliceSource plays back interleaved stereo in small reads.
type sliceSource struct {
	pcm []float32
	pos int
}

func (s *sliceSource) Read(p []float32) (int, error) {
	if s.pos >= len(s.pcm) {
		return 0, io.EOF
	}
	n := copy(p[:min(len(p), 1764)], s.pcm[s.pos:])
	s.pos += n
	return n, nil
}

type tone struct {
	midi       int
	start, dur float64 // seconds
}

// piece renders tones as decaying piano-ish notes, stereo at 44.1 kHz.
func piece(tones []tone, seconds float64) []float32 {
	n := int(seconds * SourceRate)
	mono := make([]float64, n)
	for _, tn := range tones {
		f := 440 * math.Pow(2, float64(tn.midi-69)/12)
		a, b := int(tn.start*SourceRate), min(n, int((tn.start+tn.dur)*SourceRate))
		for i := a; i < b; i++ {
			t := float64(i-a) / SourceRate
			env := math.Exp(-2.5*t) * min(1, t*200)
			mono[i] += 0.3 * env * (math.Sin(2*math.Pi*f*t) + 0.4*math.Sin(4*math.Pi*f*t) + 0.15*math.Sin(6*math.Pi*f*t))
		}
	}
	pcm := make([]float32, 2*n)
	for i, v := range mono {
		pcm[2*i], pcm[2*i+1] = float32(v), float32(v)
	}
	return pcm
}

func TestTranscribeAPiece(t *testing.T) {
	// 30 notes over 25 s: longer than the 10 s decoding span, so notes are
	// settled across several passes
	var tones []tone
	scale := []int{60, 62, 64, 65, 67, 69, 71, 72, 74, 76}
	for i := range 30 {
		tones = append(tones, tone{midi: scale[i*7%len(scale)], start: 0.3 + float64(i)*0.8, dur: 0.6})
	}
	tr := Transcribe(context.Background(), &sliceSource{pcm: piece(tones, 25)}, Options{})
	defer tr.Stop()
	deadline := time.Now().Add(30 * time.Second)
	for {
		_, done, err := tr.Known()
		if err != nil {
			t.Fatal(err)
		}
		if done {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("too slow")
		}
		time.Sleep(10 * time.Millisecond)
	}
	notes := tr.All()
	found := 0
	for _, tn := range tones {
		want := time.Duration(tn.start * float64(time.Second))
		for _, n := range notes {
			if n.MIDI == tn.midi && (n.Start-want).Abs() <= 3*FrameDuration {
				found++
				break
			}
		}
	}
	// duplicates: the same key starting twice within a few frames
	dups := 0
	for i := range notes {
		for j := i + 1; j < len(notes); j++ {
			if notes[i].MIDI == notes[j].MIDI && (notes[i].Start-notes[j].Start).Abs() < 5*FrameDuration {
				dups++
			}
		}
	}
	t.Logf("%d of %d tones found, %d notes in all, %d duplicates", found, len(tones), len(notes), dups)
	if found < len(tones)*9/10 {
		t.Errorf("found %d of %d tones", found, len(tones))
	}
	if dups > 0 {
		t.Errorf("%d duplicate notes", dups)
	}
	if got := tr.Notes(10*time.Second, 12*time.Second, nil); len(got) == 0 {
		t.Error("no notes between 10 and 12 s")
	}
}
