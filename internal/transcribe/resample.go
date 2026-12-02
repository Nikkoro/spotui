package transcribe

import "math"

// halfband halves the sample rate (44.1 to 22.05 kHz) with a low-pass FIR,
// keeping its history between calls.
type halfband struct {
	hist  []float32 // the last taps-1 inputs
	phase int       // whether the next input sample lands on an output
}

// halfTaps is the filter length: a windowed sinc cut at a quarter of the
// input rate (the new Nyquist), Blackman window.
const halfTaps = 63

var halfCoef = func() [halfTaps]float32 {
	var c [halfTaps]float32
	mid := (halfTaps - 1) / 2
	var sum float64
	for i := range c {
		x := float64(i - mid)
		v := 0.5
		if x != 0 {
			v = math.Sin(math.Pi*x/2) / (math.Pi * x)
		}
		w := 0.42 - 0.5*math.Cos(2*math.Pi*float64(i)/(halfTaps-1)) + 0.08*math.Cos(4*math.Pi*float64(i)/(halfTaps-1))
		c[i] = float32(v * w)
		sum += v * w
	}
	for i := range c {
		c[i] = float32(float64(c[i]) / sum)
	}
	return c
}()

// process appends to dst the half-rate samples of in.
func (h *halfband) process(dst, in []float32) []float32 {
	if h.hist == nil {
		h.hist = make([]float32, halfTaps-1)
	}
	buf := append(h.hist, in...)
	for i := halfTaps - 1; i < len(buf); i++ {
		if h.phase == 0 {
			var s float32
			win := buf[i-(halfTaps-1) : i+1]
			for k, c := range halfCoef {
				s += c * win[k]
			}
			dst = append(dst, s)
		}
		h.phase ^= 1
	}
	h.hist = append(h.hist[:0], buf[len(buf)-(halfTaps-1):]...)
	return dst
}
