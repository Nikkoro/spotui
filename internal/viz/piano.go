package viz

import (
	"fmt"
	"image/color"
	"strings"
	"time"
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

// RenderPiano draws the view: the notes as bars, two time steps a row
// (half blocks), over a one or two row keyboard whose keys light up in the
// colour of what plays them.
func RenderPiano(p Piano) string {
	keys := p.Hi - p.Lo + 1
	if p.Width < 1 || p.Height < 2 || keys < 1 {
		return ""
	}
	keyW := max(p.Width/keys, 1)
	kbRows := 1
	if p.Height >= 8 {
		kbRows = 2
	}
	rows := p.Height - kbRows
	steps := rows * 2 // half blocks
	stepDur := p.Fall / time.Duration(max(steps, 1))
	cols := keys * keyW

	// grid of half-cells, top step first; nil-free: zero alpha is empty
	grid := make([]color.RGBA, steps*cols)
	lit := make([]color.RGBA, keys) // key colour while it sounds
	var labels []pianoLabel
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
	for _, n := range p.Notes {
		if n.MIDI < p.Lo || n.MIDI > p.Hi || n.End <= p.Now || n.Start >= p.Now+p.Fall {
			continue
		}
		k := n.MIDI - p.Lo
		sounding := n.Start <= p.Now
		c := colourOf(n, sounding)
		if sounding {
			lit[k] = c
		}
		// step 0 is the top (now+fall), step steps-1 sits on the keyboard
		top := steps - 1 - int((n.End-p.Now)/stepDur)
		bottom := steps - 1 - int((n.Start-p.Now)/stepDur)
		top, bottom = max(top, 0), min(bottom, steps-1)
		x0, w := k*keyW, keyW // every key the same width: a grid, not a real keyboard
		for s := top; s <= bottom; s++ {
			for x := x0; x < x0+w; x++ {
				cc := c
				if s == bottom && w >= 2 {
					cc = lerp(c, color.RGBA{255, 255, 255, 255}, 0.25) // a brighter leading edge
				}
				grid[s*cols+x] = cc
			}
		}
		if p.Names && keyW >= 2 && bottom-top >= 3 {
			name := noteNames[n.MIDI%12]
			if len(name) > keyW {
				name = name[:keyW]
			}
			labels = append(labels, pianoLabel{row: bottom / 2, col: x0, text: name, bg: c})
		}
	}

	var sb strings.Builder
	fg := func(c color.RGBA) { fmt.Fprintf(&sb, "\x1b[38;2;%d;%d;%dm", c.R, c.G, c.B) }
	bg := func(c color.RGBA) { fmt.Fprintf(&sb, "\x1b[48;2;%d;%d;%dm", c.R, c.G, c.B) }
	pad := (p.Width - cols) / 2
	for r := range rows {
		sb.WriteString(strings.Repeat(" ", pad))
		for x := 0; x < cols; x++ {
			if lb, ok := labelAt(labels, r, x); ok {
				// the name, dark on the bar's colour
				bg(lb.bg)
				fg(color.RGBA{20, 20, 28, 255})
				sb.WriteString(lb.text)
				sb.WriteString("\x1b[0m")
				x += len(lb.text) - 1
				continue
			}
			up, down := grid[(2*r)*cols+x], grid[(2*r+1)*cols+x]
			switch {
			case up.A == 0 && down.A == 0:
				sb.WriteByte(' ')
			case down.A == 0:
				fg(up)
				sb.WriteString("▀\x1b[0m")
			case up.A == 0:
				fg(down)
				sb.WriteString("▄\x1b[0m")
			default:
				fg(up)
				bg(down)
				sb.WriteString("▀\x1b[0m")
			}
		}
		sb.WriteByte('\n')
	}

	// keyboard: white keys light, black keys dark, sounding keys lit
	white, black := color.RGBA{214, 214, 220, 255}, color.RGBA{36, 36, 44, 255}
	for r := range kbRows {
		sb.WriteString(strings.Repeat(" ", pad))
		for k := range keys {
			midi := p.Lo + k
			c := white
			if IsBlackKey(midi) {
				c = black
			}
			if l := lit[k]; l.A != 0 {
				c = l
			}
			if r == kbRows-1 && kbRows == 2 && IsBlackKey(midi) && lit[k].A == 0 {
				c = lerp(white, black, 0.25) // the lower row: black keys don't reach it
			}
			fg(c)
			sb.WriteString(strings.Repeat("█", keyW))
		}
		sb.WriteString("\x1b[0m")
		if r < kbRows-1 {
			sb.WriteByte('\n')
		}
	}
	return sb.String()
}

// pianoLabel is a note name written on a bar.
type pianoLabel struct {
	row, col int
	text     string
	bg       color.RGBA
}

func labelAt(labels []pianoLabel, row, col int) (pianoLabel, bool) {
	for _, l := range labels {
		if l.row == row && l.col == col {
			return l, true
		}
	}
	return pianoLabel{}, false
}

// vivid scales c so its brightest channel reaches v x 245, keeping its
// hue.
func vivid(c color.RGBA, v float64) color.RGBA {
	m := float64(max(c.R, c.G, c.B, 1))
	k := v * 245 / m
	f := func(x uint8) uint8 { return uint8(min(255, float64(x)*k)) }
	return color.RGBA{f(c.R), f(c.G), f(c.B), 255}
}
