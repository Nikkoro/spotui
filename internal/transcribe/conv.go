package transcribe

import (
	"math"
	"sync"
)

// A conv is one 2D convolution of the network over (time, frequency), as
// ONNX computes it (cross-correlation, zero padding), with its activation.
//
// To keep the inner loop a plain run over contiguous memory, the input is
// first copied into a padded buffer split by frequency phase (input column
// f*stride+j lands in phase j%stride, column f+j/stride). Then every tap
// (channel, kernel row, kernel column) is just an offset into that buffer,
// and an output row of frequencies is a sum of shifted contiguous runs times
// one weight each: convBlock, which has an assembly version on amd64.
type conv struct {
	out, in, kt, kf, stride int
	pt, pf                  int       // padding before, in time and frequency (same after)
	t, f                    int       // input size
	fo                      int       // output frequencies
	cols                    int       // columns of a phase row in the padded buffer
	rows                    int       // rows of a channel phase (t + 2*pt)
	w                       []float32 // [out][taps], taps in offs order
	b                       []float32
	offs                    []int32 // per tap, offset of (row 0, column 0)
	buf                     []float32
}

// block is how many output frequencies convBlock computes at once.
const block = 32

func newConv(w, b []float32, out, in, kt, kf, stride, pt, pf, t, f int) *conv {
	c := &conv{out: out, in: in, kt: kt, kf: kf, stride: stride, pt: pt, pf: pf, t: t, f: f}
	c.fo = (f+2*pf-kf)/stride + 1
	// enough columns that a full block read from any tap stays inside
	c.cols = (f+2*pf+stride-1)/stride + block
	c.rows = t + 2*pt
	taps := in * kt * kf
	c.offs = make([]int32, taps)
	c.w = make([]float32, out*taps)
	n := 0
	for ch := range in {
		for i := range kt {
			for j := range kf {
				ph := j % stride
				c.offs[n] = int32(((ch*stride+ph)*c.rows+i)*c.cols + j/stride)
				for o := range out {
					c.w[o*taps+n] = w[((o*in+ch)*kt+i)*kf+j]
				}
				n++
			}
		}
	}
	c.b = b
	// The kernels read whole blocks, two at a time for a single output
	// channel, without bounds checks: size the buffer for the furthest read.
	maxOff := int32(0)
	for _, o := range c.offs {
		maxOff = max(maxOff, o)
	}
	lastBlock := (c.fo - 1) / block * block
	reach := (t-1)*c.cols + lastBlock + block + int(maxOff) + block
	c.buf = make([]float32, max(in*stride*c.rows*c.cols, reach))
	return c
}

type activation int

const (
	actReLU activation = iota
	actSigmoid
)

// run computes dst (out x t x fo) from src (in x t x f).
func (c *conv) run(dst, src []float32, act activation, workers int) {
	c.load(src)
	taps := len(c.offs)
	emit := func(row []float32, f0 int, acc *[block]float32, bias float32) {
		if f0 >= len(row) {
			return
		}
		n := min(block, len(row)-f0)
		for k := range n {
			v := acc[k] + bias
			if act == actReLU {
				v = max(v, 0)
			} else {
				v = sigmoid(v)
			}
			row[f0+k] = v
		}
	}
	work := func(t0, t1 int) {
		var accA, accB [block]float32
		if c.out == 1 {
			// one output channel: two neighbouring blocks at a time
			w := c.w
			for t := t0; t < t1; t++ {
				row := dst[t*c.fo : (t+1)*c.fo]
				base := t * c.cols
				for f0 := 0; f0 < c.fo; f0 += 2 * block {
					convPair(&accA, &accB, c.buf, base+f0, base+f0+block, c.offs, w, w)
					emit(row, f0, &accA, c.b[0])
					emit(row, f0+block, &accB, c.b[0])
				}
			}
			return
		}
		// two output channels at a time, sharing the input
		for o := 0; o < c.out; o += 2 {
			wA, wB := c.w[o*taps:(o+1)*taps], c.w[(o+1)*taps:(o+2)*taps]
			for t := t0; t < t1; t++ {
				rowA := dst[(o*c.t+t)*c.fo : (o*c.t+t+1)*c.fo]
				rowB := dst[((o+1)*c.t+t)*c.fo : ((o+1)*c.t+t+1)*c.fo]
				base := t * c.cols
				for f0 := 0; f0 < c.fo; f0 += block {
					convPair(&accA, &accB, c.buf, base+f0, base+f0, c.offs, wA, wB)
					emit(rowA, f0, &accA, c.b[o])
					emit(rowB, f0, &accB, c.b[o+1])
				}
			}
		}
	}
	if workers <= 1 {
		work(0, c.t)
		return
	}
	var wg sync.WaitGroup
	for i := range workers {
		t0, t1 := i*c.t/workers, (i+1)*c.t/workers
		wg.Add(1)
		go func() { defer wg.Done(); work(t0, t1) }()
	}
	wg.Wait()
}

// load copies src into the padded, phase-split buffer.
func (c *conv) load(src []float32) {
	clear(c.buf)
	for ch := range c.in {
		for t := range c.t {
			in := src[(ch*c.t+t)*c.f : (ch*c.t+t+1)*c.f]
			for x, v := range in {
				p := x + c.pf // column in the padded input
				ph, col := p%c.stride, p/c.stride
				c.buf[((ch*c.stride+ph)*c.rows+t+c.pt)*c.cols+col] = v
			}
		}
	}
}

func sigmoid(x float32) float32 {
	return float32(1 / (1 + math.Exp(-float64(x))))
}

// convBlockGo is convBlock in plain Go: acc[k] = sum over taps of
// w[tap] * buf[base+offs[tap]+k], k < block.
func convBlockGo(acc *[block]float32, buf []float32, base int, offs []int32, w []float32) {
	*acc = [block]float32{}
	for i, off := range offs {
		s := buf[base+int(off):][:block]
		wv := w[i]
		for k := range block {
			acc[k] += wv * s[k]
		}
	}
}

// dotGo is dot in plain Go.
func dotGo(a, b []float32) float32 {
	b = b[:len(a)]
	var s0, s1, s2, s3 float32
	i := 0
	for ; i+4 <= len(a); i += 4 {
		s0 += a[i] * b[i]
		s1 += a[i+1] * b[i+1]
		s2 += a[i+2] * b[i+2]
		s3 += a[i+3] * b[i+3]
	}
	for ; i < len(a); i++ {
		s0 += a[i] * b[i]
	}
	return s0 + s1 + s2 + s3
}
