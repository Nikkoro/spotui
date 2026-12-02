//go:build amd64

package transcribe

import (
	"unsafe"

	"golang.org/x/sys/cpu"
)

// useAVX2 picks the assembly kernels (AVX2 and FMA, on every x86-64 CPU
// since about 2013); without them the plain Go ones run.
var useAVX2 = cpu.X86.HasAVX2 && cpu.X86.HasFMA

//go:noescape
func convPairAVX2(accA, accB *[block]float32, bufA, bufB *float32, offs *int32, wA, wB *float32, n int)

//go:noescape
func dotAVX2(a, b *float32, n int) float32

// convPair computes two blocks at once: accA from wA at bufA[baseA:], accB
// from wB at bufB[baseB:]. The caller has checked that every tap's block
// lies inside buf.
func convPair(accA, accB *[block]float32, buf []float32, baseA, baseB int, offs []int32, wA, wB []float32) {
	if !useAVX2 || len(offs) == 0 {
		convBlockGo(accA, buf, baseA, offs, wA)
		convBlockGo(accB, buf, baseB, offs, wB)
		return
	}
	_ = wA[len(offs)-1]
	_ = wB[len(offs)-1]
	p := unsafe.Pointer(unsafe.SliceData(buf))
	convPairAVX2(accA, accB, (*float32)(unsafe.Add(p, 4*baseA)), (*float32)(unsafe.Add(p, 4*baseB)),
		unsafe.SliceData(offs), unsafe.SliceData(wA), unsafe.SliceData(wB), len(offs))
}

func dot(a, b []float32) float32 {
	b = b[:len(a)]
	n := len(a) &^ 31
	if !useAVX2 || n == 0 {
		return dotGo(a, b)
	}
	s := dotAVX2(unsafe.SliceData(a), unsafe.SliceData(b), n)
	if n < len(a) {
		s += dotGo(a[n:], b[n:])
	}
	return s
}
