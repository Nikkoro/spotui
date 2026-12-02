// Package transcribe turns audio into notes with Spotify's Basic Pitch
// model (ICASSP 2022, Apache-2.0; third_party/basic-pitch), run in pure Go.
//
// The network takes two seconds of mono audio at 22,050 Hz and gives, for
// 172 frames (86 a second), how likely each of the 88 piano keys sounds
// (note), starts (onset), and a finer pitch contour (3 bins a semitone).
// tools/basicpitch has the NumPy reference this follows op by op and the
// script that exports the weights and the test goldens.
package transcribe

import (
	_ "embed"
	"encoding/binary"
	"fmt"
	"math"
)

//go:embed basicpitch.bin
var weightsBin []byte

// tensor is one constant of the model.
type tensor struct {
	shape []int
	data  []float32
}

// loadWeights reads basicpitch.bin: "BPW1", a count, then per tensor its
// name, rank, shape and little-endian float32 data.
func loadWeights(b []byte) (map[string]tensor, error) {
	if len(b) < 8 || string(b[:4]) != "BPW1" {
		return nil, fmt.Errorf("transcribe: weights: bad header")
	}
	r := b[4:]
	u32 := func() (int, error) {
		if len(r) < 4 {
			return 0, fmt.Errorf("transcribe: weights: truncated")
		}
		v := binary.LittleEndian.Uint32(r)
		r = r[4:]
		return int(v), nil
	}
	n, err := u32()
	if err != nil {
		return nil, err
	}
	out := make(map[string]tensor, n)
	for range n {
		l, err := u32()
		if err != nil || len(r) < l {
			return nil, fmt.Errorf("transcribe: weights: truncated name")
		}
		name := string(r[:l])
		r = r[l:]
		rank, err := u32()
		if err != nil {
			return nil, err
		}
		shape := make([]int, rank)
		size := 1
		for i := range shape {
			if shape[i], err = u32(); err != nil {
				return nil, err
			}
			size *= shape[i]
		}
		if len(r) < 4*size {
			return nil, fmt.Errorf("transcribe: weights: %s truncated", name)
		}
		data := make([]float32, size)
		for i := range data {
			data[i] = math.Float32frombits(binary.LittleEndian.Uint32(r[4*i:]))
		}
		r = r[4*size:]
		out[name] = tensor{shape: shape, data: data}
	}
	return out, nil
}
