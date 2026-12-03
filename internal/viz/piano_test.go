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
		Now:   now, Fall: 2 * s, Lo: 60, Hi: 71, Width: 12, Height: 11, // one column a key, 8 rows over the keys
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
		Now: now, Fall: 2 * time.Second, Lo: 60, Hi: 71, Width: 12, Height: 11,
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

func TestKeyboardRows(t *testing.T) {
	for h, want := range map[int]int{4: 1, 5: 1, 6: 2, 9: 2, 10: 3, 13: 3, 14: 4, 30: 4} {
		if got := keyboardRows(h); got != want {
			t.Errorf("height %d: %d keyboard rows, want %d", h, got, want)
		}
	}
}

// keyboardFrame renders an octave from C4 over a 3-row keyboard (the
// black keys the top two), keyW columns a key, with one note on key.
func keyboardFrame(r *PianoRenderer, keyW, key int, now time.Duration) {
	r.Render(Piano{
		Notes: []PianoNote{{Start: time.Second, End: 2 * time.Second, MIDI: key, Velocity: 0.8}},
		Now:   now, Fall: 2 * time.Second, Lo: 60, Hi: 71, Width: 12 * keyW, Height: 12,
		Low: color.RGBA{120, 40, 200, 255}, High: color.RGBA{255, 60, 120, 255},
	})
}

func TestPianoKeyboard(t *testing.T) {
	var r PianoRenderer
	cell := func(keyW, row, col int) kbCell { return r.kb[row*12*keyW+col] }
	white := func(c color.RGBA) kbCell { return kbCell{r: '█', fg: c} }

	// two columns a key, nothing playing: an octave is 24 columns, C 0-2
	// D 3-6 E 7-9 F 10-12 G 13-16 A 17-20 B 21-23, each white key its
	// lane and half of each black lane beside it; C# over the middle of
	// columns 2-3, D# 6-7, F# 12-13, G# 16-17, A# 20-21
	keyboardFrame(&r, 2, 60, 0)
	line := kbCell{r: '▏', fg: pianoSeparator, bg: pianoWhite}
	for _, tc := range []struct {
		row, col int
		want     kbCell
	}{
		{0, 0, white(pianoWhite)},                              // C
		{0, 2, kbCell{r: '▌', fg: pianoWhite, bg: pianoBlack}}, // C, then C#
		{0, 3, kbCell{r: '▌', fg: pianoBlack, bg: pianoWhite}}, // C#, then D: a column wide
		{1, 3, kbCell{r: '▌', fg: pianoBlack, bg: pianoWhite}}, // two rows of three
		{2, 2, white(pianoWhite)},                              // under C#: C
		{2, 3, line},                                           // then D, the line between cells
		{0, 6, kbCell{r: '▌', fg: pianoWhite, bg: pianoBlack}}, // D, then D#
		{0, 7, kbCell{r: '▌', fg: pianoBlack, bg: pianoWhite}}, // D#, then E
		{2, 6, white(pianoWhite)},                              // under D#: D
		{2, 7, line},                                           // then E
		{0, 10, line},                                          // E|F, where their lanes meet
		{2, 10, line},
		{0, 13, kbCell{r: '▌', fg: pianoBlack, bg: pianoWhite}}, // F#, then G
		{2, 13, line},                                           // F|G under it
	} {
		if got := cell(2, tc.row, tc.col); got != tc.want {
			t.Errorf("two columns, row %d col %d: %+v, want %+v", tc.row, tc.col, got, tc.want)
		}
	}

	// the white keys are as wide as each other, give or take a column (a
	// line between two keys always falls between two cells), and each
	// sits under its own lane
	for _, keyW := range []int{1, 2, 3} {
		keyboardFrame(&r, keyW, 60, 0)
		width := map[int16]int{}
		for h, m := range r.whiteAt {
			width[m]++
			if h > 0 && h%2 == 1 && r.whiteAt[h-1] != m {
				t.Errorf("%d columns a key: two white keys meet inside column %d", keyW, h/2)
			}
		}
		lo, hi := 1<<30, 0
		for m, w := range width {
			if m != 60 && m != 71 { // the ends may be cut
				lo, hi = min(lo, w), max(hi, w)
			}
		}
		if hi-lo > 2 {
			t.Errorf("%d columns a key: white keys from %d to %d half columns wide", keyW, lo, hi)
		}
		for k := range 12 {
			if IsBlackKey(60 + k) {
				continue
			}
			for h := 2 * k * keyW; h < 2*(k+1)*keyW; h++ {
				if r.whiteAt[h] != int16(60+k) {
					t.Errorf("%d columns a key: half column %d of %s's lane is under %d", keyW, h, noteNames[k], r.whiteAt[h])
				}
			}
		}
	}

	// one column a key: black keys a whole column, a white key's below
	keyboardFrame(&r, 1, 60, 0)
	if got := cell(1, 0, 1); got != white(pianoBlack) {
		t.Errorf("one column, C#: %+v", got)
	}
	if got := cell(1, 2, 1); got != white(pianoWhite) {
		t.Errorf("one column, under C#: %+v", got)
	}
	if got := cell(1, 2, 2); got != line {
		t.Errorf("one column, D: %+v", got)
	}

	// D sounding lights all of D, its parts beside and under C# and D#
	// too, up to its lines and not past them
	keyboardFrame(&r, 2, 62, 1500*time.Millisecond)
	d := cell(2, 0, 4).fg
	if d == pianoWhite || d.A == 0 {
		t.Fatalf("D not lit: %+v", cell(2, 0, 4))
	}
	if cell(2, 0, 3).bg != d || cell(2, 0, 6).fg != d || cell(2, 2, 6).fg != d {
		t.Errorf("D's parts by the black keys are not lit: %+v %+v %+v", cell(2, 0, 3), cell(2, 0, 6), cell(2, 2, 6))
	}
	if got := cell(2, 2, 3); got != (kbCell{r: '▏', fg: pianoSeparator, bg: d}) {
		t.Errorf("D's line to C: %+v", got)
	}
	if cell(2, 2, 2) != white(pianoWhite) || cell(2, 2, 7) != line {
		t.Errorf("D's light spills to C or E: %+v %+v", cell(2, 2, 2), cell(2, 2, 7))
	}

	// C# sounding lights its rectangle only, not the white keys under it
	keyboardFrame(&r, 2, 61, 1500*time.Millisecond)
	if c := cell(2, 0, 3); c.fg == pianoBlack || c.bg != pianoWhite {
		t.Errorf("C# not lit: %+v", c)
	}
	if c := cell(2, 2, 2); c.fg != pianoWhite {
		t.Errorf("under C#, lit: %+v", c)
	}

	// after the note the key dims back: part lit, then not at all
	keyboardFrame(&r, 2, 62, 2*time.Second+pianoFade/2)
	if c := cell(2, 0, 4).fg; c == pianoWhite || c == d {
		t.Errorf("half way through the fade: %+v (lit %+v)", c, d)
	}
	keyboardFrame(&r, 2, 62, 2*time.Second+pianoFade)
	if c := cell(2, 0, 4).fg; c != pianoWhite {
		t.Errorf("after the fade: %+v", c)
	}
}

func TestPianoGuides(t *testing.T) {
	// an empty view from A3: a faint line, no background, at the left edge
	// of the C and the F lanes (B|C, E|F), nowhere else
	out := RenderPiano(Piano{Now: 0, Fall: time.Second, Lo: 57, Hi: 68, Width: 24, Height: 12})
	line := strings.Split(out, "\n")[0]
	cells := parseCells(line)
	if len(cells) != 24 {
		t.Fatalf("%d cells: %q", len(cells), line)
	}
	for col, c := range cells {
		want := ' '
		if col == 6 || col == 16 { // C4, F4
			want = '▏'
		}
		if c.r != want || c.bg != "" {
			t.Errorf("col %d: %q (bg %q), want %q", col, c.r, c.bg, want)
		}
	}
}

// A black key's notes are a darker shade than a white key's, so a note on
// a black key reads as one at a glance.
func TestPianoBlackNotesDarker(t *testing.T) {
	var r PianoRenderer
	r.Render(Piano{
		Notes: []PianoNote{
			{Start: 1500 * time.Millisecond, End: 2 * time.Second, MIDI: 60, Velocity: 0.8},
			{Start: 1500 * time.Millisecond, End: 2 * time.Second, MIDI: 61, Velocity: 0.8},
		},
		Now: time.Second, Fall: 2 * time.Second, Lo: 60, Hi: 71, Width: 24, Height: 12,
		Low: color.RGBA{255, 60, 120, 255}, High: color.RGBA{255, 60, 120, 255}, // one colour
	})
	depth := len(r.grid) / 12
	// the body of the bar: its dimmest eighth (the leading edge is lighter)
	bright := func(k int) uint8 {
		m := uint8(255)
		for _, c := range r.grid[k*depth : (k+1)*depth] {
			if c.A != 0 {
				m = min(m, max(c.R, c.G, c.B))
			}
		}
		return m
	}
	if w, b := bright(0), bright(1); b == 255 || float64(b) > 0.7*float64(w) {
		t.Errorf("C# as bright as %d, C %d", b, w)
	}
}
