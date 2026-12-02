package viz

import (
	"image/color"
	"math"
	"strconv"
	"time"
	"unicode/utf8"
)

// PianoNote is a note for the piano view, in track time.
type PianoNote struct {
	Start, End time.Duration
	MIDI       int
	Velocity   float32 // 0..1
}

// Piano describes one frame of the piano view: notes fall from the top
// and land on the keyboard at the bottom when they sound.
type Piano struct {
	Notes  []PianoNote
	Now    time.Duration // the playhead
	Fall   time.Duration // time from the top of the view to the keyboard
	Lo, Hi int           // MIDI keys shown, inclusive
	Width  int
	Height int
	Low    color.RGBA // colour of the lowest key's notes
	High   color.RGBA // and of the highest
	Names  bool       // note names on bars wide enough
}

var noteNames = [12]string{"C", "C#", "D", "D#", "E", "F", "F#", "G", "G#", "A", "A#", "B"}

// IsBlackKey reports whether a MIDI key is a black key.
func IsBlackKey(midi int) bool {
	switch midi % 12 {
	case 1, 3, 6, 8, 10:
		return true
	}
	return false
}

// PianoKeys picks the keys to show for a view width: two columns a key
// when at least three octaves fit, else one, centred on centre (a MIDI
// key) and kept within the 88 piano keys.
func PianoKeys(width, centre int) (lo, hi, keyW int) {
	keyW = 1
	if width/2 >= 37 {
		keyW = 2
	}
	n := min(width/keyW, 88)
	lo = centre - n/2
	lo = max(21, min(lo, 109-n))
	return lo, lo + n - 1, keyW
}

// The falling notes are drawn in eighths of a cell, so a note moves down
// 1/8 cell at a time. A cell shows at most two colours, one above the
// other: a lower eighth block in the bottom colour over the top one as
// background. Where one of them is empty it must stay so (no background:
// the terminal, or the Windows Terminal shader, shows through), so a note
// ending part way down a cell needs an upper block instead. Only the
// upper 1/8 and 1/2 are block elements; the others are from Unicode 13's
// Symbols for Legacy Computing (Cascadia Code, Windows Terminal's font,
// has them).
const eighthsPerRow = 8

var upperEighths = [9]rune{' ', '▔', '\U0001FB82', '\U0001FB83', '▀', '\U0001FB84', '\U0001FB85', '\U0001FB86', '█'}

// PianoRenderer draws frames of the piano view, keeping its buffers from
// one frame to the next: the view is redrawn 60 times a second.
type PianoRenderer struct {
	grid   []color.RGBA // the falling area, key by key, eighths top first; zero alpha: empty
	lit    []color.RGBA // key colour while it sounds
	labels []pianoLabel // rows x keys
	out    ansiOut
}

// pianoLabel is a note name written on a bar.
type pianoLabel struct {
	text string
	bg   color.RGBA
}

// RenderPiano draws one frame with buffers of its own.
func RenderPiano(p Piano) string {
	var r PianoRenderer
	return r.Render(p)
}

// Render draws the view: the notes as bars, in eighths of a cell, over a
// one or two row keyboard whose keys light up in the colour of what plays
// them.
func (pr *PianoRenderer) Render(p Piano) string {
	keys := p.Hi - p.Lo + 1
	if p.Width < 1 || p.Height < 2 || keys < 1 || p.Fall <= 0 {
		return ""
	}
	keyW := max(p.Width/keys, 1)
	kbRows := 1
	if p.Height >= 8 {
		kbRows = 2
	}
	rows := p.Height - kbRows
	depth := rows * eighthsPerRow // eighths from the top of the view to the keyboard

	pr.grid = resize(pr.grid, keys*depth)
	pr.lit = resize(pr.lit, keys)
	pr.labels = resize(pr.labels, rows*keys)

	colourOf := func(n PianoNote, sounding bool) color.RGBA {
		t := float64(n.MIDI-p.Lo) / float64(max(keys-1, 1))
		// neon: the hue of the gradient at full brightness, louder notes
		// brighter
		c := vivid(lerp(p.Low, p.High, t), 0.7+0.3*float64(min(max(n.Velocity, 0), 1)))
		if sounding {
			c = lerp(c, color.RGBA{255, 255, 255, 255}, 0.35)
		}
		return c
	}
	// eighths a nanosecond; a time's place: depth at now, 0 at now+fall
	scale := float64(depth) / float64(p.Fall)
	at := func(t time.Duration) int {
		return depth - int(math.Round(float64(t-p.Now)*scale))
	}
	for _, n := range p.Notes {
		if n.MIDI < p.Lo || n.MIDI > p.Hi || n.End <= p.Now || n.Start >= p.Now+p.Fall {
			continue
		}
		k := n.MIDI - p.Lo
		sounding := n.Start <= p.Now
		c := colourOf(n, sounding)
		if sounding {
			pr.lit[k] = c
		}
		// the bottom edge is the note's start; the length is rounded on
		// its own so it stays the same while the note falls
		bottom := at(n.Start)
		top := bottom - max(int(math.Round(float64(n.End-n.Start)*scale)), 1)
		top, bottom = max(top, 0), min(bottom, depth)
		if bottom <= top {
			continue
		}
		lane := pr.grid[k*depth : (k+1)*depth]
		edge := bottom // the brighter leading edge: half a cell, on wide keys
		if keyW >= 2 && at(n.Start) <= depth {
			edge = max(bottom-eighthsPerRow/2, top)
		}
		for e := top; e < edge; e++ {
			lane[e] = c
		}
		hi := lerp(c, color.RGBA{255, 255, 255, 255}, 0.25)
		for e := edge; e < bottom; e++ {
			lane[e] = hi
		}
		if p.Names && keyW >= 2 && bottom-top >= 2*eighthsPerRow {
			// on the lowest row the bar fills, above the edge
			first, last := (top+eighthsPerRow-1)/eighthsPerRow, edge/eighthsPerRow-1
			if last >= first {
				name := noteNames[n.MIDI%12]
				if len(name) > keyW {
					name = name[:keyW]
				}
				pr.labels[last*keys+k] = pianoLabel{text: name, bg: c}
			}
		}
	}

	w := &pr.out
	w.reset()
	pad := (p.Width - keys*keyW) / 2
	for r := range rows {
		w.spaces(pad)
		for k := range keys {
			cell := pr.grid[k*depth+r*eighthsPerRow:][:eighthsPerRow]
			top, bottom, split := splitCell((*[eighthsPerRow]color.RGBA)(cell))
			x := 0
			if lb := pr.labels[r*keys+k]; lb.text != "" {
				// the name, dark on the bar's colour
				w.setBg(lb.bg)
				w.setFg(color.RGBA{20, 20, 28, 255})
				w.text(lb.text)
				x = len(lb.text)
			}
			for ; x < keyW; x++ {
				w.cell(top, bottom, split)
			}
		}
		w.endLine(true)
	}

	// keyboard: white keys light, black keys dark, sounding keys lit
	white, black := color.RGBA{214, 214, 220, 255}, color.RGBA{36, 36, 44, 255}
	for r := range kbRows {
		w.spaces(pad)
		for k := range keys {
			midi := p.Lo + k
			c := white
			if IsBlackKey(midi) {
				c = black
			}
			if l := pr.lit[k]; l.A != 0 {
				c = l
			}
			if r == kbRows-1 && kbRows == 2 && IsBlackKey(midi) && pr.lit[k].A == 0 {
				c = lerp(white, black, 0.25) // the lower row: black keys don't reach it
			}
			w.noBg()
			w.setFg(c)
			for range keyW {
				w.rune('█')
			}
		}
		w.endLine(r < kbRows-1)
	}
	return string(w.b)
}

// resize returns s with n zero values, reusing its memory.
func resize[T any](s []T, n int) []T {
	if cap(s) < n {
		return make([]T, n)
	}
	s = s[:n]
	clear(s)
	return s
}

// splitCell picks how to show a cell's eight eighths (top first) with at
// most two colours: top over bottom, the top one split eighths high (8:
// the whole cell). It keeps as many eighths right as it can, counting an
// empty eighth drawn or a coloured one left out twice, so a note's edges
// stay where they are; a third colour, a note shorter than a cell or a
// gap inside one, is rounded away.
func splitCell(c *[eighthsPerRow]color.RGBA) (top, bottom color.RGBA, split int) {
	uniform := true
	for _, x := range c[1:] {
		if x != c[0] {
			uniform = false
			break
		}
	}
	if uniform {
		return c[0], c[0], eighthsPerRow
	}
	// the colours in the cell, and for each how many of the first i
	// eighths have it; how many of them are empty
	var cols [eighthsPerRow]color.RGBA
	var pre [eighthsPerRow][eighthsPerRow + 1]int8
	var empty [eighthsPerRow + 1]int8
	for i, x := range c {
		empty[i+1] = empty[i]
		if x.A == 0 {
			empty[i+1]++
		}
	}
	// miss weighs showing eighths from..to-1 in colour j
	miss := func(j, from, to int) int {
		m := to - from - int(pre[j][to]-pre[j][from])
		if cols[j].A == 0 {
			return 2 * m
		}
		return m + int(empty[to]-empty[from])
	}
	n := 0
	for _, x := range c {
		found := false
		for j := range n {
			if cols[j] == x {
				found = true
				break
			}
		}
		if !found {
			cols[n] = x
			n++
		}
	}
	for j := range n {
		for i, x := range c {
			pre[j][i+1] = pre[j][i]
			if x == cols[j] {
				pre[j][i+1]++
			}
		}
	}
	best := 3 * eighthsPerRow
	for i := range n { // top colour
		for j := range n { // bottom colour
			if i == j {
				continue
			}
			for s := 1; s < eighthsPerRow; s++ {
				if m := miss(i, 0, s) + miss(j, s, eighthsPerRow); m < best {
					best, top, bottom, split = m, cols[i], cols[j], s
				}
			}
		}
	}
	// one colour for the whole cell, if that is closer
	for j := range n {
		if m := miss(j, 0, eighthsPerRow); m < best {
			best, top, bottom, split = m, cols[j], cols[j], eighthsPerRow
		}
	}
	return top, bottom, split
}

// ansiOut builds the frame, sending a colour only when it changes.
type ansiOut struct {
	b            []byte
	fg, bg       color.RGBA
	hasFg, hasBg bool
}

func (w *ansiOut) reset() {
	w.b = w.b[:0]
	w.hasFg, w.hasBg = false, false
}

func (w *ansiOut) rgb(c color.RGBA) {
	w.b = strconv.AppendInt(w.b, int64(c.R), 10)
	w.b = append(w.b, ';')
	w.b = strconv.AppendInt(w.b, int64(c.G), 10)
	w.b = append(w.b, ';')
	w.b = strconv.AppendInt(w.b, int64(c.B), 10)
	w.b = append(w.b, 'm')
}

func (w *ansiOut) setFg(c color.RGBA) {
	if !w.hasFg || w.fg != c {
		w.b = append(w.b, "\x1b[38;2;"...)
		w.rgb(c)
		w.fg, w.hasFg = c, true
	}
}

func (w *ansiOut) setBg(c color.RGBA) {
	if !w.hasBg || w.bg != c {
		w.b = append(w.b, "\x1b[48;2;"...)
		w.rgb(c)
		w.bg, w.hasBg = c, true
	}
}

// noBg drops the background, so the next cell is transparent.
func (w *ansiOut) noBg() {
	if w.hasBg {
		w.b = append(w.b, "\x1b[0m"...)
		w.hasFg, w.hasBg = false, false
	}
}

func (w *ansiOut) rune(r rune) { w.b = utf8.AppendRune(w.b, r) }
func (w *ansiOut) text(s string) {
	w.b = append(w.b, s...)
}

func (w *ansiOut) spaces(n int) {
	if n <= 0 {
		return
	}
	w.noBg()
	for range n {
		w.b = append(w.b, ' ')
	}
}

// endLine closes the line's colours, and starts a new line if nl.
func (w *ansiOut) endLine(nl bool) {
	if w.hasFg || w.hasBg {
		w.b = append(w.b, "\x1b[0m"...)
		w.hasFg, w.hasBg = false, false
	}
	if nl {
		w.b = append(w.b, '\n')
	}
}

// cell draws a cell split as splitCell says: top over bottom, the top
// split eighths high. An empty part stays transparent.
func (w *ansiOut) cell(top, bottom color.RGBA, split int) {
	if split <= 0 {
		top, split = bottom, eighthsPerRow
	}
	if split >= eighthsPerRow {
		bottom = top
	}
	switch {
	case top.A == 0 && bottom.A == 0:
		w.noBg()
		w.b = append(w.b, ' ')
	case top == bottom:
		w.noBg()
		w.setFg(top)
		w.rune('█')
	case top.A == 0:
		w.noBg()
		w.setFg(bottom)
		w.rune(eighths[eighthsPerRow-split])
	case bottom.A == 0:
		w.noBg()
		w.setFg(top)
		w.rune(upperEighths[split])
	default:
		w.setFg(bottom)
		w.setBg(top)
		w.rune(eighths[eighthsPerRow-split])
	}
}

// vivid scales c so its brightest channel reaches v x 245, keeping its
// hue.
func vivid(c color.RGBA, v float64) color.RGBA {
	m := float64(max(c.R, c.G, c.B, 1))
	k := v * 245 / m
	f := func(x uint8) uint8 { return uint8(min(255, float64(x)*k)) }
	return color.RGBA{f(c.R), f(c.G), f(c.B), 255}
}
