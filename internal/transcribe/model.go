package transcribe

import (
	"fmt"
	"math"
	"sync"
)

// The model's fixed sizes (basic_pitch/constants.py).
const (
	SampleRate    = 22050
	WindowSamples = 43844 // 2 s minus one hop
	Hop           = 256
	Frames        = 172 // per window
	Keys          = 88  // piano keys, MIDI 21 (A0) to 108 (C8)
	ContourBins   = 264 // 3 per semitone
	FramesPerSec  = float64(SampleRate) / Hop

	cqtBins    = 309 // CQT bins kept (of 9 octaves x 36)
	cqtOctaves = 9
	cqtPerOct  = 36
	cqtTaps    = 256
	harmonicsN = 8
	lowestMIDI = 21
)

// harmonicShifts are the CQT bin shifts that line up harmonics 0.5, 1, 2
// ... 7 with the fundamental (3 bins a semitone).
var harmonicShifts = [harmonicsN]int{-36, 0, 36, 57, 72, 84, 93, 101}

// Output is one window's activations, frame by frame.
type Output struct {
	Note    []float32 // Frames x Keys
	Onset   []float32 // Frames x Keys
	Contour []float32 // Frames x ContourBins
}

// Model runs the network. It keeps its buffers between calls, so a Model is
// not safe for concurrent use; make one per goroutine.
type Model struct {
	cqtRe, cqtIm []float32 // 36 x 256
	lowpass      []float32 // 256
	cqtScale     []float32 // 309
	bnScale, bnB float32
	onset1       *conv
	contour1     *conv
	contour2     *conv
	note1        *conv
	note2        *conv
	onset2       *conv
	workers      int

	// buffers
	oct  [cqtOctaves][]float32
	mag  []float32 // Frames x 309
	harm []float32 // 8 x Frames x 264
	c1   []float32 // 8 x Frames x 264
	o1   []float32 // 33 x Frames x 88: note then the 32 onset features
	n1   []float32 // 32 x Frames x 88
	out  Output
}

var (
	weightsOnce sync.Once
	weights     map[string]tensor
	weightsErr  error
)

// New makes a Model. workers is how many goroutines the convolutions may
// use (1 or less: none besides the caller).
func New(workers int) (*Model, error) {
	weightsOnce.Do(func() { weights, weightsErr = loadWeights(weightsBin) })
	if weightsErr != nil {
		return nil, weightsErr
	}
	get := func(name string, shape ...int) ([]float32, error) {
		t, ok := weights[name]
		if !ok {
			return nil, fmt.Errorf("transcribe: weights: no %s", name)
		}
		size := 1
		for _, s := range shape {
			size *= s
		}
		if len(t.data) != size {
			return nil, fmt.Errorf("transcribe: weights: %s has %d values, want %d", name, len(t.data), size)
		}
		return t.data, nil
	}
	m := &Model{workers: max(workers, 1)}
	var err error
	must := func(dst *[]float32, name string, shape ...int) {
		if err == nil {
			*dst, err = get(name, shape...)
		}
	}
	must(&m.cqtRe, "cqt.re", cqtPerOct, cqtTaps)
	must(&m.cqtIm, "cqt.im", cqtPerOct, cqtTaps)
	must(&m.lowpass, "cqt.lowpass", cqtTaps)
	must(&m.cqtScale, "cqt.scale", cqtBins)
	var bs, bb []float32
	must(&bs, "bn.scale", 1)
	must(&bb, "bn.bias", 1)
	mk := func(name string, out, in, kt, kf, stride, pt, pf, inF int) *conv {
		var w, b []float32
		must(&w, name+".w", out, in, kt, kf)
		must(&b, name+".b", out)
		if err != nil {
			return nil
		}
		return newConv(w, b, out, in, kt, kf, stride, pt, pf, Frames, inF)
	}
	m.onset1 = mk("onset1", 32, harmonicsN, 5, 5, 3, 2, 1, ContourBins)
	m.contour1 = mk("contour1", 8, harmonicsN, 3, 39, 1, 1, 19, ContourBins)
	m.contour2 = mk("contour2", 1, 8, 5, 5, 1, 2, 2, ContourBins)
	m.note1 = mk("note1", 32, 1, 7, 7, 3, 3, 2, ContourBins)
	m.note2 = mk("note2", 1, 32, 7, 3, 1, 3, 1, Keys)
	m.onset2 = mk("onset2", 1, 33, 3, 3, 1, 1, 1, Keys)
	if err != nil {
		return nil, err
	}
	m.bnScale, m.bnB = bs[0], bb[0]

	n := WindowSamples
	for o := range cqtOctaves {
		m.oct[o] = make([]float32, n+2*128)
		n = (n+2*127-cqtTaps)/2 + 1
	}
	m.mag = make([]float32, Frames*cqtBins)
	m.harm = make([]float32, harmonicsN*Frames*ContourBins)
	m.c1 = make([]float32, 8*Frames*ContourBins)
	m.o1 = make([]float32, 33*Frames*Keys)
	m.n1 = make([]float32, 32*Frames*Keys)
	m.out = Output{
		Note:    make([]float32, Frames*Keys),
		Onset:   make([]float32, Frames*Keys),
		Contour: make([]float32, Frames*ContourBins),
	}
	return m, nil
}

// Run computes one window. audio holds WindowSamples samples at
// SampleRate, mono, about -1..1. The result is reused by the next Run.
func (m *Model) Run(audio []float32) (*Output, error) {
	if len(audio) != WindowSamples {
		return nil, fmt.Errorf("transcribe: %d samples, want %d", len(audio), WindowSamples)
	}
	m.cqt(audio)
	m.normLog()
	m.harmonics()

	// Onset features go to channels 1..32 of o1, after the note channel.
	m.onset1.run(m.o1[Frames*Keys:], m.harm, actReLU, m.workers)
	m.contour1.run(m.c1, m.harm, actReLU, m.workers)
	m.contour2.run(m.out.Contour, m.c1, actSigmoid, m.workers)
	m.note1.run(m.n1, m.out.Contour, actReLU, m.workers)
	m.note2.run(m.o1[:Frames*Keys], m.n1, actSigmoid, m.workers)
	copy(m.out.Note, m.o1[:Frames*Keys])
	m.onset2.run(m.out.Onset, m.o1, actSigmoid, m.workers)
	return &m.out, nil
}

// cqt is the constant-Q transform as the model computes it (nnAudio's
// CQT2010v2): the top octave from the audio, then each lower one from the
// audio low-passed and halved, 36 bins an octave, magnitudes into m.mag.
func (m *Model) cqt(audio []float32) {
	x := audio
	for o := range cqtOctaves {
		stride := Hop >> o
		xp := reflectPad(m.oct[o][:len(x)+256], x, 128)
		x = xp[128 : 128+len(x)] // where x lives now, if it was in this buffer
		// octave o fills bins from the top down; 9 x 36 = 324, the lowest
		// 15 dropped
		first := (cqtOctaves-1-o)*cqtPerOct - (cqtOctaves*cqtPerOct - cqtBins)
		for f := range Frames {
			seg := xp[f*stride : f*stride+cqtTaps]
			row := m.mag[f*cqtBins:]
			for k := range cqtPerOct {
				bin := first + k
				if bin < 0 {
					continue
				}
				re := dot(seg, m.cqtRe[k*cqtTaps:(k+1)*cqtTaps])
				im := dot(seg, m.cqtIm[k*cqtTaps:(k+1)*cqtTaps])
				s := m.cqtScale[bin]
				re, im = re*s, im*s
				row[bin] = float32(math.Sqrt(float64(re*re + im*im)))
			}
		}
		if o < cqtOctaves-1 {
			x = m.downsample(x, o)
		}
	}
}

// downsample low-passes x and keeps every second sample (zero padding of
// 127 each side, 256 taps; the padding is handled by clipping the filter).
// The result goes into the next octave's buffer, after the room its
// reflect padding needs.
func (m *Model) downsample(x []float32, o int) []float32 {
	n := (len(x)+2*127-cqtTaps)/2 + 1
	out := m.oct[o+1][256 : 256+n]
	for i := range n {
		start := 2*i - 127 // first input sample under the filter
		lo, hi := max(start, 0), min(start+cqtTaps, len(x))
		out[i] = dot(x[lo:hi], m.lowpass[lo-start:hi-start])
	}
	return out
}

// reflectPad writes x into dst[p:p+len(x)] with p samples mirrored on each
// side (the edge itself not repeated). x may lie in dst itself: it is moved
// first, then mirrored from its new place.
func reflectPad(dst, x []float32, p int) []float32 {
	n := len(x)
	tmp := dst[p : p+n]
	copy(tmp, x)
	for i := 1; i <= p; i++ {
		dst[p-i] = tmp[i]
		dst[p+n-1+i] = tmp[n-1-i]
	}
	return dst
}

// normLog turns magnitudes into dB, scaled to 0..1 over the window (the
// model's NormalizedLog), then its batch norm.
func (m *Model) normLog() {
	lo, hi := float32(math.Inf(1)), float32(math.Inf(-1))
	for i, v := range m.mag {
		db := float32(10 * math.Log10(float64(v*v+1e-10)))
		m.mag[i] = db
		lo, hi = min(lo, db), max(hi, db)
	}
	span := hi - lo
	for i, v := range m.mag {
		x := float32(0)
		if span != 0 {
			x = (v - lo) / span
		}
		m.mag[i] = x*m.bnScale + m.bnB
	}
}

// harmonics stacks the CQT shifted so each channel's bin f holds harmonic
// h of the pitch at f, zero past the ends, 264 bins.
func (m *Model) harmonics() {
	for c, s := range harmonicShifts {
		for t := range Frames {
			row := m.mag[t*cqtBins : (t+1)*cqtBins]
			dst := m.harm[(c*Frames+t)*ContourBins : (c*Frames+t+1)*ContourBins]
			for f := range dst {
				src := f + s
				if src >= 0 && src < cqtBins {
					dst[f] = row[src]
				} else {
					dst[f] = 0
				}
			}
		}
	}
}
