//go:build amd64

package transcribe

import "testing"

// TestPlainGoKernels runs the golden comparison without the assembly, as
// CPUs without AVX2 would.
func TestPlainGoKernels(t *testing.T) {
	if !useAVX2 {
		t.Skip("no AVX2 here: the plain Go kernels are what the other tests ran")
	}
	useAVX2 = false
	defer func() { useAVX2 = true }()
	TestMatchesOnnxruntime(t)
}
