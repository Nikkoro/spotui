package transcribe

import (
	"bytes"
	"compress/gzip"
	"encoding/binary"
	"io"
	"math"
	"os"
	"testing"
)

// testSignals are built exactly as tools/basicpitch/export.py builds them.
func testSignals() map[string][]float32 {
	t := func(i int) float64 { return float64(i) / SampleRate }
	sig := map[string][]float32{}
	chord := make([]float32, WindowSamples)
	sweep := make([]float32, WindowSamples)
	mel := make([]float32, WindowSamples)
	noise := make([]float32, WindowSamples)
	for i := range WindowSamples {
		x := t(i)
		var c float64
		for _, f := range []float64{261.6256, 329.6276, 391.9954} {
			c += 0.3 * math.Sin(2*math.Pi*f*x)
		}
		chord[i] = float32(c)
		sweep[i] = float32(0.5 * math.Sin(2*math.Pi*(55*x+400*x*x)))
	}
	for n, f := range []float64{440.0, 493.8833, 523.2511, 659.2551} {
		a, b := int(float64(n)*0.5*SampleRate), min(WindowSamples, int(float64(n+1)*0.5*SampleRate))
		for i := a; i < b; i++ {
			tt := float64(i-a) / SampleRate
			mel[i] = float32(0.4 * math.Exp(-3*tt) * (math.Sin(2*math.Pi*f*tt) + 0.3*math.Sin(4*math.Pi*f*tt)))
		}
	}
	s := uint32(12345)
	for i := range noise {
		s = 1664525*s + 1013904223
		noise[i] = float32((float64(s)/(1<<32) - 0.5) * 0.2)
	}
	sig["chord"], sig["sweep"], sig["melody"], sig["noise"] = chord, sweep, mel, noise
	return sig
}

func golden(t testing.TB, name string) (note, onset, contour4 []float32) {
	raw, err := os.ReadFile("testdata/" + name + ".f32.gz")
	if err != nil {
		t.Fatal(err)
	}
	zr, err := gzip.NewReader(bytes.NewReader(raw))
	if err != nil {
		t.Fatal(err)
	}
	b, err := io.ReadAll(zr)
	if err != nil {
		t.Fatal(err)
	}
	f := make([]float32, len(b)/4)
	for i := range f {
		f[i] = math.Float32frombits(binary.LittleEndian.Uint32(b[4*i:]))
	}
	n := Frames * Keys
	return f[:n], f[n : 2*n], f[2*n:]
}

// TestMatchesOnnxruntime compares with the original model's outputs
// (onnxruntime, exported by tools/basicpitch/export.py).
func TestMatchesOnnxruntime(t *testing.T) {
	for _, workers := range []int{1, 3} {
		m, err := New(workers)
		if err != nil {
			t.Fatal(err)
		}
		for name, audio := range testSignals() {
			out, err := m.Run(audio)
			if err != nil {
				t.Fatal(err)
			}
			note, onset, contour4 := golden(t, name)
			worst := func(got, want []float32) (d float64) {
				for i := range want {
					d = max(d, math.Abs(float64(got[i]-want[i])))
				}
				return d
			}
			var c4 []float32
			for f := range Frames {
				for b := 0; b < ContourBins; b += 4 {
					c4 = append(c4, out.Contour[f*ContourBins+b])
				}
			}
			dn, do, dc := worst(out.Note, note), worst(out.Onset, onset), worst(c4, contour4)
			t.Logf("%s (workers %d): note %.1e onset %.1e contour %.1e", name, workers, dn, do, dc)
			if dn > 5e-3 || do > 5e-3 || dc > 5e-3 {
				t.Errorf("%s: off from onnxruntime by note %.1e onset %.1e contour %.1e", name, dn, do, dc)
			}
		}
	}
}
