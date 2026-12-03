package viz

import (
	"cmp"
	"image/color"
	"math"
	"slices"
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

const (
	// pianoGap is the gap, in eighths of a cell, before a note that
	// repeats the key: the same size at any zoom, so it reads as a
	// separator. Two eighths, as one is often rounded away where two
	// colours share a cell.
	pianoGap = 2
	// pianoEdge is how tall, in eighths, the brighter leading edge that
	// marks where every note starts is.
	pianoEdge = 3
	// pianoBlink is the least time a key goes dark between two notes on
	// it: two frames at 60 fps.
	pianoBlink = 35 * time.Millisecond
	// pianoFade is how long a key takes to dim back after its note.
	pianoFade = 200 * time.Millisecond
	// pianoBlackShade is how bright a black key's notes are against a white
	// key's at the same loudness.
	pianoBlackShade = 0.55
)

// PianoRenderer draws frames of the piano view, keeping its buffers from
// one frame to the next: the view is redrawn 60 times a second.
type PianoRenderer struct {
	grid             []color.RGBA // the falling area, key by key, eighths top first; zero alpha: empty
	lit              []color.RGBA // key colour while it sounds
	litAmt           []float32    // how lit each key is, 0..1: it dims back after a note
	kb               []kbCell     // the keyboard's cells
	whiteAt, blackAt []int16      // per half column: the white key (MIDI), the black one over it (key+1, 0 none)
	labels           []pianoLabel // rows x keys
	order            []int32      // the notes on screen, by key and start
	out              ansiOut
}

// pianoLabel is a note name written on a bar.
type pianoLabel struct {
	text   string
	fg, bg color.RGBA
}

// RenderPiano draws one frame with buffers of its own.
func RenderPiano(p Piano) string {
	var r PianoRenderer
	return r.Render(p)
}

// Render draws the view: the notes as bars, in eighths of a cell, over a
// keyboard whose keys light up in the colour of what plays them.
func (pr *PianoRenderer) Render(p Piano) string {
	keys := p.Hi - p.Lo + 1
	if p.Width < 1 || p.Height < 2 || keys < 1 || p.Fall <= 0 {
		return ""
	}
	keyW := max(p.Width/keys, 1)
	kbRows := keyboardRows(p.Height)
	rows := p.Height - kbRows
	depth := rows * eighthsPerRow // eighths from the top of the view to the keyboard

	pr.grid = resize(pr.grid, keys*depth)
	pr.lit = resize(pr.lit, keys)
	pr.litAmt = resize(pr.litAmt, keys)
	pr.labels = resize(pr.labels, rows*keys)

	colourOf := func(n PianoNote, sounding bool) color.RGBA {
		t := float64(n.MIDI-p.Lo) / float64(max(keys-1, 1))
		// neon: the hue of the gradient at full brightness, louder notes
		// brighter
		v := 0.7 + 0.3*float64(min(max(n.Velocity, 0), 1))
		lighten := 0.35
		if IsBlackKey(n.MIDI) {
			// a black key's notes in a darker shade, as Neothesia and
			// Synthesia draw them: a note on a black key reads as one at a
			// glance
			v *= pianoBlackShade
			lighten = 0.2
		}
		c := vivid(lerp(p.Low, p.High, t), v)
		if sounding {
			c = lerp(c, color.RGBA{255, 255, 255, 255}, lighten)
		}
		return c
	}
	// eighths a nanosecond; a time's place: depth at now, 0 at now+fall
	scale := float64(depth) / float64(p.Fall)
	at := func(t time.Duration) int {
		return depth - int(math.Round(float64(t-p.Now)*scale))
	}
	// a key goes dark this long between two notes on it, at least: the
	// gap's fall time, or a couple of frames when notes fall fast
	blink := max(time.Duration(float64(pianoGap)/scale), pianoBlink)

	// the notes on screen by key, then start, so each knows the next one
	// on its key
	pr.order = pr.order[:0]
	for i, n := range p.Notes {
		if n.MIDI >= p.Lo && n.MIDI <= p.Hi && n.End+pianoFade > p.Now && n.Start < p.Now+p.Fall+blink {
			pr.order = append(pr.order, int32(i))
		}
	}
	slices.SortFunc(pr.order, func(a, b int32) int {
		na, nb := &p.Notes[a], &p.Notes[b]
		if na.MIDI != nb.MIDI {
			return na.MIDI - nb.MIDI
		}
		return cmp.Compare(na.Start, nb.Start)
	})
	for j, i := range pr.order {
		n := p.Notes[i]
		var next *PianoNote // the next note on this key
		if j+1 < len(pr.order) && p.Notes[pr.order[j+1]].MIDI == n.MIDI {
			next = &p.Notes[pr.order[j+1]]
		}
		k := n.MIDI - p.Lo

		// the key sounds from the start, and before a repeat it goes
		// dark for a moment, so two hits read as two
		end := n.End
		if next != nil && next.Start < end+blink {
			end = min(end, next.Start) - blink
		}
		sounding := n.Start <= p.Now && p.Now < end
		c := colourOf(n, sounding)
		switch {
		case sounding:
			pr.lit[k], pr.litAmt[k] = c, 1
		case n.Start <= p.Now && end == n.End && p.Now < end+pianoFade:
			// the key dims back after the note (before a repeat it
			// blinks instead)
			if a := float32(1 - (p.Now-end).Seconds()/pianoFade.Seconds()); a > pr.litAmt[k] {
				pr.lit[k], pr.litAmt[k] = colourOf(n, true), a
			}
		}
		// the bottom edge is the note's start; the length is rounded on
		// its own so it stays the same while the note falls
		bottom := at(n.Start)
		top := bottom - max(int(math.Round(float64(n.End-n.Start)*scale)), 1)
		if next != nil {
			// the same gap before every repeat, whatever the zoom
			if nb := at(next.Start) + pianoGap; nb > top {
				top = min(nb, bottom-1)
			}
		}
		leading := bottom <= depth // the start not yet on the keys
		top, bottom = max(top, 0), min(bottom, depth)
		if bottom <= top {
			continue
		}
		lane := pr.grid[k*depth : (k+1)*depth]
		edge := bottom // where the brighter leading edge starts
		if leading {
			edge = max(bottom-pianoEdge, top)
		}
		for e := top; e < edge; e++ {
			lane[e] = c
		}
		edgeLight := 0.4
		if IsBlackKey(n.MIDI) {
			edgeLight = 0.25 // the black key's notes stay dark
		}
		hi := lerp(c, color.RGBA{255, 255, 255, 255}, edgeLight)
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
				fg := color.RGBA{20, 20, 28, 255}
				if IsBlackKey(n.MIDI) {
					fg = color.RGBA{235, 235, 240, 255}
				}
				pr.labels[last*keys+k] = pianoLabel{text: name, fg: fg, bg: c}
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
			if pc := (p.Lo + k) % 12; top.A == 0 && bottom.A == 0 && k > 0 && (pc == 0 || pc == 5) {
				w.guide(keyW) // B|C, E|F: a faint line where white keys touch
				continue
			}
			x := 0
			if lb := pr.labels[r*keys+k]; lb.text != "" {
				// the name, dark on a white key's bar, light on a black's
				w.setBg(lb.bg)
				w.setFg(lb.fg)
				w.text(lb.text)
				x = len(lb.text)
			}
			for ; x < keyW; x++ {
				w.cell(top, bottom, split)
			}
		}
		w.endLine(true)
	}

	cols := keys * keyW
	kb := pr.keyboard(p.Lo, keys, keyW, kbRows)
	for r := range kbRows {
		w.spaces(pad)
		for _, c := range kb[r*cols : (r+1)*cols] {
			if c.bg.A == 0 {
				w.noBg()
			} else {
				w.setBg(c.bg)
			}
			w.setFg(c.fg)
			w.rune(c.r)
		}
		w.endLine(r < kbRows-1)
	}
	return string(w.b)
}

// The keyboard's colours.
var (
	pianoWhite     = color.RGBA{214, 214, 220, 255}
	pianoBlack     = color.RGBA{36, 36, 44, 255}
	pianoSeparator = color.RGBA{80, 80, 92, 255} // the line between two white keys
	pianoGuide     = color.RGBA{58, 58, 72, 255} // the faint line up from B|C and E|F
)

// keyboardRows is how tall the keyboard is in a view h rows high: 2 to 4
// rows, so the keys read as keys, one in a very small view.
func keyboardRows(h int) int {
	if h < 6 {
		return 1
	}
	return min(max((h+2)/4, 2), 4)
}

// kbCell is a cell of the keyboard.
type kbCell struct {
	r      rune
	fg, bg color.RGBA // bg with zero alpha: none
}

// keyboard lays out the keyboard, rows x keys*keyW cells, in half
// columns. The notes fall in lanes of one width for every key; on the
// keyboard each white key takes its own lane and its share of the black
// lanes beside it (blackShare), so white keys meet under the black ones as
// on a piano. The black keys sit over the middle two half columns of their
// lanes (a column wide), over the top two thirds; a thin line parts white
// keys where they touch. A key lit by a note takes its colour all over,
// white or black, up to its lines.
func (pr *PianoRenderer) keyboard(lo, keys, keyW, rows int) []kbCell {
	cols := keys * keyW
	halves := 2 * cols
	pr.kb = resize(pr.kb, rows*cols)
	pr.whiteAt = resize(pr.whiteAt, halves)
	pr.blackAt = resize(pr.blackAt, halves)
	for m := lo - 1; m <= lo+keys; m++ {
		if IsBlackKey(m) {
			continue
		}
		// its own lane, and the share of the black lanes beside it
		from, to := (m-lo)*keyW, (m-lo+1)*keyW
		if IsBlackKey(m - 1) {
			from -= keyW - blackShare(m-1, keyW)
		}
		if IsBlackKey(m + 1) {
			to += blackShare(m+1, keyW)
		}
		for h := max(2*from, 0); h < min(2*to, halves); h++ {
			pr.whiteAt[h] = int16(m)
		}
	}
	for k := range keys {
		if IsBlackKey(lo + k) {
			c := (2*k + 1) * keyW
			pr.blackAt[c-1], pr.blackAt[c] = int16(k+1), int16(k+1)
		}
	}
	blackRows := rows
	if rows >= 2 {
		blackRows = (2*rows + 1) / 3
	}
	lit := func(base color.RGBA, k int) color.RGBA {
		if k < 0 || k >= keys || pr.litAmt[k] <= 0 {
			return base
		}
		return lerp(base, pr.lit[k], float64(pr.litAmt[k]))
	}
	for r := range rows {
		top := r < blackRows
		black := func(h int) bool { return top && pr.blackAt[h] != 0 }
		colour := func(h int) color.RGBA {
			if black(h) {
				return lit(pianoBlack, int(pr.blackAt[h])-1)
			}
			return lit(pianoWhite, int(pr.whiteAt[h])-lo)
		}
		// a line between two white keys that touch, before half h
		parted := func(h int) bool {
			return h > 0 && !black(h) && !black(h-1) && pr.whiteAt[h] != pr.whiteAt[h-1]
		}
		row := pr.kb[r*cols : (r+1)*cols]
		for c := range row {
			h := 2 * c
			left, right := colour(h), colour(h+1)
			switch {
			case left != right:
				row[c] = kbCell{r: '▌', fg: left, bg: right}
			case parted(h + 1):
				row[c] = kbCell{r: '│', fg: pianoSeparator, bg: left}
			case parted(h):
				row[c] = kbCell{r: '▏', fg: pianoSeparator, bg: left}
			default:
				row[c] = kbCell{r: '█', fg: left}
			}
		}
	}
	return pr.kb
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
// the whole cell). It keeps as many eighths right as it can. An empty
// eighth drawn in a colour counts four times, a coloured one left out
// twice: a note's edges stay where they are, the gap between two notes
// on a key shows even inside a cell, and a note in the cell never
// vanishes. A third colour (a brighter edge, a sliver of a note) is
// rounded away.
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
		return m + 3*int(empty[to]-empty[from])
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
	best := math.MaxInt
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
	// one colour for the whole cell, if that is closer; never all empty
	// when something is there
	for j := range n {
		if cols[j].A == 0 {
			continue
		}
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

// guide draws an empty cell of a C or an F lane, keyW columns: a faint
// line at its left edge, where the white keys touch (B|C, E|F), so the
// octave reads in groups of two and three black keys as on the keyboard.
// No background: the shader shows around it.
func (w *ansiOut) guide(keyW int) {
	w.noBg()
	w.setFg(pianoGuide)
	w.rune('▏')
	for range keyW - 1 {
		w.b = append(w.b, ' ')
	}
}

// blackShare is how many columns of a black key's lane go, below it, to
// the white key on its left (the rest to the one on its right). The white
// keys meet in the middle of the lane, under the black key, or for an odd
// key width on the side that keeps the white keys about as wide as each
// other: with two columns a key they are 3 or 4 columns wide, with one 1
// or 2. Every edge falls between two cells, so a lit key never spills
// past its line.
func blackShare(midi, keyW int) int {
	if keyW%2 == 0 {
		return keyW / 2
	}
	switch midi % 12 {
	case 3, 10: // D#, A#: to E, B
		return keyW / 2
	}
	return (keyW + 1) / 2
}
