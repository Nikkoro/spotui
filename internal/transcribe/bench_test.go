package transcribe

import (
	"context"
	"testing"
	"time"
)

// BenchmarkWindow runs the whole network on one 2 s window. The reference:
// onnxruntime takes about 35 ms a window on one thread, 33 ms on all, on
// the machine this was written on (2-core Xeon, AVX-512).
func BenchmarkWindow(b *testing.B) {
	for _, workers := range []int{1, 2} {
		b.Run(map[int]string{1: "1worker", 2: "2workers"}[workers], func(b *testing.B) {
			m, err := New(workers)
			if err != nil {
				b.Fatal(err)
			}
			audio := testSignals()["chord"]
			b.ResetTimer()
			start := time.Now()
			for b.Loop() {
				if _, err := m.Run(audio); err != nil {
					b.Fatal(err)
				}
			}
			per := time.Since(start) / time.Duration(b.N)
			b.ReportMetric(float64(per.Microseconds())/1000, "ms/window")
			b.ReportMetric((2*time.Second).Seconds()/per.Seconds(), "x-realtime")
		})
	}
}

// BenchmarkStages times each part of the network on one goroutine.
func BenchmarkStages(b *testing.B) {
	m, err := New(1)
	if err != nil {
		b.Fatal(err)
	}
	audio := testSignals()["chord"]
	m.Run(audio)
	stage := func(name string, f func()) {
		b.Run(name, func(b *testing.B) {
			for b.Loop() {
				f()
			}
		})
	}
	stage("cqt", func() { m.cqt(audio) })
	stage("normlog+harmonics", func() { m.cqt(audio); m.normLog(); m.harmonics() })
	stage("onset1", func() { m.onset1.run(m.o1[Frames*Keys:], m.harm, actReLU, 1) })
	stage("contour1", func() { m.contour1.run(m.c1, m.harm, actReLU, 1) })
	stage("contour2", func() { m.contour2.run(m.out.Contour, m.c1, actSigmoid, 1) })
	stage("note1", func() { m.note1.run(m.n1, m.out.Contour, actReLU, 1) })
	stage("note2", func() { m.note2.run(m.o1[:Frames*Keys], m.n1, actSigmoid, 1) })
	stage("onset2", func() { m.onset2.run(m.out.Onset, m.o1, actSigmoid, 1) })
}

// BenchmarkTrack transcribes 25 s of audio end to end: resampling, the
// network on one goroutine, note creation.
func BenchmarkTrack(b *testing.B) {
	var tones []tone
	for i := range 30 {
		tones = append(tones, tone{midi: 60 + i%12, start: 0.3 + float64(i)*0.8, dur: 0.6})
	}
	pcm := piece(tones, 25)
	b.ResetTimer()
	start := time.Now()
	for b.Loop() {
		tr := Transcribe(context.Background(), &sliceSource{pcm: pcm}, Options{})
		<-tr.finish
	}
	per := time.Since(start) / time.Duration(b.N)
	b.ReportMetric(25/per.Seconds(), "x-realtime")
}
