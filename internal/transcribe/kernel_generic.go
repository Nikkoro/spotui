//go:build !amd64

package transcribe

func convPair(accA, accB *[block]float32, buf []float32, baseA, baseB int, offs []int32, wA, wB []float32) {
	convBlockGo(accA, buf, baseA, offs, wA)
	convBlockGo(accB, buf, baseB, offs, wB)
}

func dot(a, b []float32) float32 { return dotGo(a, b) }
