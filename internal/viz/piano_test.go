package viz

import (
	"image/color"
	"math"
	"regexp"
	"strings"
	"testing"
	"time"
	"unicode/utf8"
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

// benchPiano is a busy frame: chords and a fast melody over three octaves,
// about seventy notes on screen, at a common view size.
func benchPiano() Piano {
	ms := time.Millisecond
	var notes []PianoNote
	for i := range 40 {
		t := time.Duration(i) * 150 * ms
		notes = append(notes, PianoNote{Start: t, End: t + 140*ms, MIDI: 72 + (i*5)%12, Velocity: 0.8})
		if i%4 == 0 {
			for _, k := range []int{48, 55, 60, 64} {
				notes = append(notes, PianoNote{Start: t, End: t + 580*ms, MIDI: k + i%3, Velocity: 0.6})
			}
		}
	}
	return Piano{
		Notes: notes, Now: 2 * time.Second, Fall: 2500 * ms,
		Lo: 36, Hi: 95, Width: 120, Height: 16,
		Low: color.RGBA{120, 40, 200, 255}, High: color.RGBA{255, 60, 120, 255}, Names: true,
	}
}

func BenchmarkRenderPiano(b *testing.B) {
	p := benchPiano()
	b.ReportAllocs()
	for i := 0; b.Loop(); i++ {
		p.Now = 2*time.Second + time.Duration(i%60)*16*time.Millisecond
		_ = RenderPiano(p)
	}
}

// pianoFrame renders one note falling on a narrow view.
func pianoFrame(now time.Duration) string {
	s := time.Second
	return RenderPiano(Piano{
		Notes: []PianoNote{{Start: 2 * s, End: 2*s + 400*time.Millisecond, MIDI: 60, Velocity: 0.8}},
		Now:   now, Fall: 2 * s, Lo: 60, Hi: 71, Width: 12, Height: 10, // one column a key: no brighter edge
		Low: color.RGBA{120, 40, 200, 255}, High: color.RGBA{255, 60, 120, 255},
	})
}

func TestPianoEighths(t *testing.T) {
	// 8 rows above the keyboard over 2 s: an eighth of a cell is 31.25 ms
	prev := pianoFrame(time.Second)
	moves := 0
	for i := 1; i <= 32; i++ {
		f := pianoFrame(time.Second + time.Duration(i)*31250*time.Microsecond)
		if f != prev {
			moves++
		}
		prev = f
	}
	if moves < 30 {
		t.Errorf("the note moved %d times in 32 eighths of a cell", moves)
	}
	// the empty parts of the cells at a lone note's two ends get no
	// background: the terminal, or the shader, shows through
	for i := range 64 {
		now := time.Second + time.Duration(i)*15*time.Millisecond
		f := pianoFrame(now)
		// the note in eighths from the top: 64 to the keys, 32 a second;
		// an end part way down a cell leaves part of it empty
		bottom := 64 - int(math.Round((2*time.Second-now).Seconds()*32))
		top := bottom - 13
		lines := strings.Split(f, "\n")
		for _, e := range []int{top, bottom} {
			if e%8 == 0 || e < 0 || e > 64 {
				continue
			}
			if c := parseCells(lines[e/8])[0]; c.bg != "" {
				t.Fatalf("frame %d: the cell at eighth %d (%q) has a background:\n%q", i, e, c.r, f)
			}
		}
	}
}

// termCell is a cell of rendered output: its character, its colours as
// sent ("" when none).
type termCell struct {
	r      rune
	fg, bg string
}

// parseCells splits a rendered line into cells, following the colours.
func parseCells(line string) []termCell {
	var cells []termCell
	var fg, bg string
	for i := 0; i < len(line); {
		if m := ansi.FindStringIndex(line[i:]); m != nil && m[0] == 0 {
			seq := line[i : i+m[1]]
			switch {
			case seq == "\x1b[0m":
				fg, bg = "", ""
			case strings.HasPrefix(seq, "\x1b[38;"):
				fg = seq
			case strings.HasPrefix(seq, "\x1b[48;"):
				bg = seq
			}
			i += m[1]
			continue
		}
		r, n := utf8.DecodeRuneInString(line[i:])
		cells = append(cells, termCell{r, fg, bg})
		i += n
	}
	return cells
}

func TestSplitCell(t *testing.T) {
	a, b := color.RGBA{200, 0, 0, 255}, color.RGBA{0, 0, 200, 255}
	var e color.RGBA
	for _, tc := range []struct {
		cell        [8]color.RGBA
		top, bottom color.RGBA
		split       int
	}{
		{[8]color.RGBA{a, a, a, a, a, a, a, a}, a, a, 8},
		{[8]color.RGBA{e, e, e, a, a, a, a, a}, e, a, 3},
		{[8]color.RGBA{a, a, a, a, a, e, e, e}, a, e, 5},
		{[8]color.RGBA{b, b, a, a, a, a, a, a}, b, a, 2},
		{[8]color.RGBA{a, a, a, e, a, a, a, a}, a, a, 8}, // a gap inside the cell rounds away
		{[8]color.RGBA{a, a, a, e, e, a, a, a}, a, e, 3}, // two eighths of gap show
		{[8]color.RGBA{a, a, a, a, b, b, b, e}, a, e, 7}, // the empty eighth stays empty
	} {
		top, bottom, split := splitCell(&tc.cell)
		if split == 8 {
			bottom = top
		}
		if top != tc.top || bottom != tc.bottom || split != tc.split {
			t.Errorf("%v: %v over %v at %d", tc.cell, top, bottom, split)
		}
	}
}

// BenchmarkPianoRenderer is what the view does: one renderer, its buffers
// kept from frame to frame.
func BenchmarkPianoRenderer(b *testing.B) {
	p := benchPiano()
	var r PianoRenderer
	b.ReportAllocs()
	for i := 0; b.Loop(); i++ {
		p.Now = 2*time.Second + time.Duration(i%60)*16*time.Millisecond
		_ = r.Render(p)
	}
}

// repeatPiano has two notes on one key, back to back.
func repeatPiano(now time.Duration) Piano {
	ms := time.Millisecond
	return Piano{
		Notes: []PianoNote{
			{Start: 1500 * ms, End: 2000 * ms, MIDI: 60, Velocity: 0.8},
			{Start: 1000 * ms, End: 1500 * ms, MIDI: 60, Velocity: 0.8},
		},
		Now: now, Fall: 2 * time.Second, Lo: 60, Hi: 71, Width: 12, Height: 10,
		Low: color.RGBA{120, 40, 200, 255}, High: color.RGBA{255, 60, 120, 255},
	}
}

func TestPianoRepeatGap(t *testing.T) {
	var r PianoRenderer
	for i := range 64 {
		now := 200*time.Millisecond + time.Duration(i)*1953125*time.Nanosecond // 1/16 eighth
		f := r.Render(repeatPiano(now))
		// in eighths from the top: 64 at the keys, 32 a second
		nb := 64 - int(math.Round((1500*time.Millisecond-now).Seconds()*32))
		lane := r.grid[:64]
		for e := nb; e < nb+pianoGap; e++ {
			if lane[e].A != 0 {
				t.Fatalf("frame %d: eighth %d between the notes is drawn", i, e)
			}
		}
		if lane[nb-1].A == 0 || lane[nb+pianoGap].A == 0 {
			t.Fatalf("frame %d: the gap is wider than %d eighths", i, pianoGap)
		}
		// and it shows: a cell over the gap has a part left empty
		lines := strings.Split(f, "\n")
		shows := false
		for _, row := range []int{nb / 8, (nb + pianoGap - 1) / 8} {
			if c := parseCells(lines[row])[0]; c.bg == "" && c.r != '█' {
				shows = true
			}
		}
		if !shows {
			t.Errorf("frame %d: the gap at eighth %d is rounded away:\n%q", i, nb, f)
		}
	}
}

func TestPianoRepeatBlink(t *testing.T) {
	ms := time.Millisecond
	var r PianoRenderer
	for _, tc := range []struct {
		now time.Duration
		lit bool
	}{
		{0, false},
		{1200 * ms, true},  // the first note
		{1480 * ms, false}, // just before the repeat: dark
		{1520 * ms, true},  // the second
		{1900 * ms, true},
	} {
		p := repeatPiano(tc.now)
		r.Render(p)
		if lit := r.lit[0].A != 0; lit != tc.lit {
			t.Errorf("at %v the key is lit %v, want %v", tc.now, lit, tc.lit)
		}
	}
	// a note on its own stays lit to its end
	p := repeatPiano(1480 * ms)
	p.Notes = p.Notes[1:]
	r.Render(p)
	if r.lit[0].A == 0 {
		t.Error("a lone note went dark before its end")
	}
}
