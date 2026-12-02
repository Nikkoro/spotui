package viz

import (
	"image/color"
	"regexp"
	"strings"
	"testing"
	"time"
)

var ansi = regexp.MustCompile(`\x1b\[[0-9;]*m`)

func TestRenderPiano(t *testing.T) {
	s := time.Second
	p := Piano{
		Notes: []PianoNote{
			{Start: 0, End: s, MIDI: 61, Velocity: 0.8},                           // sounding now: C#4 lit
			{Start: 1200 * time.Millisecond, End: 2 * s, MIDI: 64, Velocity: 0.7}, // falling
			{Start: 5 * s, End: 6 * s, MIDI: 67, Velocity: 0.9},                   // beyond the view
			{Start: 0, End: s, MIDI: 30, Velocity: 0.9},                           // outside the keys
		},
		Now: 500 * time.Millisecond, Fall: 2500 * time.Millisecond,
		Lo: 48, Hi: 84, Width: 80, Height: 12,
		Low: color.RGBA{120, 40, 200, 255}, High: color.RGBA{255, 60, 120, 255}, Names: true,
	}
	out := RenderPiano(p)
	lines := strings.Split(out, "\n")
	if len(lines) != 12 {
		t.Fatalf("%d lines", len(lines))
	}
	plain := ansi.ReplaceAllString(out, "")
	if !strings.Contains(plain, "E") {
		t.Errorf("no note name on the falling E:\n%s", plain)
	}
	if strings.Count(plain, "█") < 2*37 {
		t.Error("no keyboard")
	}
	// the sounding key takes the note's (brightened) colour, not white
	if !strings.Contains(lines[len(lines)-1], "\x1b[38;2;") {
		t.Error("keyboard without colours")
	}
	if RenderPiano(Piano{Width: 0, Height: 5, Lo: 60, Hi: 72}) != "" {
		t.Error("empty view should be empty")
	}
}

func TestPianoKeys(t *testing.T) {
	lo, hi, w := PianoKeys(100, 60)
	if w != 2 || hi-lo+1 != 50 || lo > 60 || hi < 60 {
		t.Errorf("100 cols around C4: %d..%d, %d wide", lo, hi, w)
	}
	lo, hi, w = PianoKeys(60, 100) // near the top: kept on the piano
	if w != 1 || hi != 108 || hi-lo+1 != 60 {
		t.Errorf("60 cols around E7: %d..%d, %d wide", lo, hi, w)
	}
	lo, hi, _ = PianoKeys(300, 60)
	if lo != 21 || hi != 108 {
		t.Errorf("wide: %d..%d", lo, hi)
	}
}
