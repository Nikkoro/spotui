package ui

import (
	"strings"
	"time"

	"github.com/charmbracelet/lipgloss"

	"github.com/Nikkoro/spotui/internal/transcribe"
	"github.com/Nikkoro/spotui/internal/viz"
)

// The piano view (experimental, visualizer style "piano"): the notes of
// the track, transcribed ahead of playback by internal/transcribe, fall
// onto a keyboard and land as they sound.

// WithPiano gives the model the transcriptions (nil: no piano view).
func (m Model) WithPiano(p *transcribe.Manager) Model {
	m.piano = p
	m.pianoDraw = &pianoDraw{}
	return m
}

// pianoDraw holds the piano view's buffers from one frame to the next,
// and the key the keyboard is centred on.
type pianoDraw struct {
	notes  []transcribe.Note
	shown  []viz.PianoNote
	render viz.PianoRenderer

	centre    int    // MIDI key the keys shown are centred on
	centreURI string // the track it was picked for
}

// pianoCentreSlack is how far, in keys, the notes' centre may drift
// before the keyboard follows it.
const pianoCentreSlack = 3

// steadyCentre keeps the keyboard where it is while the notes' centre
// (want; hasNotes false: no notes to go by) stays within a few keys of
// it. It is worked out again every frame from the notes about to fall,
// and would otherwise shift the whole view a key at a time back and forth.
func (d *pianoDraw) steadyCentre(uri string, want int, hasNotes bool) int {
	if d.centreURI == uri && (!hasNotes || max(want-d.centre, d.centre-want) <= pianoCentreSlack) {
		return d.centre
	}
	d.centre, d.centreURI = want, uri
	return want
}

// pianoOn reports whether the piano view can show: turned on and wired.
func (m Model) pianoOn() bool {
	return m.piano != nil && m.cfg != nil && m.cfg.Piano.Enabled
}

// pianoVisible reports whether the piano view is on screen; it is then
// drawn 60 times a second.
func (m Model) pianoVisible() bool {
	return m.vizStyle == "piano" && m.vizVisible() && m.pianoOn()
}

// positionMoves reports whether the playback position is moving on.
func (m Model) positionMoves() bool {
	return !m.paused && !m.stopped && !m.buffering
}

// pianoTarget is what is heard: the player's position less the output's
// buffer.
func (m Model) pianoTarget() time.Duration {
	return time.Duration(m.position()-int64(m.vizDelayMs())) * time.Millisecond
}

// pianoClock is the piano view's playhead. The position the player
// reports is extrapolated between its events and snaps to each new one, a
// few tens of milliseconds forward or back: on falling notes each snap
// shows as a jerk. The clock runs on by itself instead and eases into
// the reported position, never stepping back while playing; a seek, a
// skip or a pause puts it there at once.
type pianoClock struct {
	now time.Duration
	uri string
	set bool
}

const (
	// pianoSnap is the gap from the reported position from which the
	// clock jumps rather than eases: a seek or a skip.
	pianoSnap = 300 * time.Millisecond
	// pianoEase is how long the clock takes to make up most of a gap.
	pianoEase = 150 * time.Millisecond
)

// step advances the clock by dt seconds towards target.
func (c *pianoClock) step(target time.Duration, uri string, moving bool, dt float64) {
	if !c.set || uri != c.uri || !moving {
		c.now, c.uri, c.set = target, uri, true
		return
	}
	next := c.now + time.Duration(dt*float64(time.Second))
	gap := target - next
	if gap > pianoSnap || gap < -pianoSnap {
		c.now = target
		return
	}
	next += time.Duration(float64(gap) * min(1, dt/pianoEase.Seconds()))
	c.now = max(next, c.now)
}

// pianoTime is the playhead the piano view draws: the eased clock while
// it runs for this track, else what is heard.
func (m Model) pianoTime() time.Duration {
	target := m.pianoTarget()
	if c := m.pianoClock; c.set && c.uri == m.currentURI() && m.positionMoves() {
		// a clock left behind (the view was hidden) is not shown
		if d := target - c.now; d <= pianoSnap && d >= -pianoSnap {
			return c.now
		}
	}
	return target
}

// viewPiano draws the piano view in the visualizer's place.
func (m Model) viewPiano(width, height int) string {
	hint := func(s string) string {
		return lipgloss.Place(width, height, lipgloss.Center, lipgloss.Center, m.theme.dim.Render(s))
	}
	switch {
	case !m.pianoOn():
		return hint("The piano view is off: Settings → Visualizer → Piano view")
	case m.track == nil:
		return hint("")
	case !strings.HasPrefix(m.track.Uri, "spotify:track:"):
		return hint("No notes for episodes")
	}
	cfg := m.cfg.Piano
	fall := time.Duration(max(cfg.FallMs, 500)) * time.Millisecond
	now := m.pianoTime()
	d := m.pianoDraw
	if d == nil {
		d = &pianoDraw{}
	}
	notes, known, done := m.piano.Notes(m.track.Uri, now-2*time.Second, now+8*time.Second, d.notes[:0])
	d.notes = notes

	shown := d.shown[:0]
	var sum, weight float64
	for _, n := range notes {
		if n.Velocity*100 < float32(cfg.MinVelocity) {
			continue
		}
		shown = append(shown, viz.PianoNote{Start: n.Start, End: n.End, MIDI: n.MIDI, Velocity: n.Velocity})
		dur := (n.End - n.Start).Seconds()
		sum += float64(n.MIDI) * dur
		weight += dur
	}
	centre := 60
	if weight > 0 {
		centre = int(sum/weight + 0.5)
	}
	centre = d.steadyCentre(m.track.Uri, centre, weight > 0)
	if cfg.Range == "full" {
		centre = 64
	}
	d.shown = shown
	lo, hi, _ := viz.PianoKeys(width, centre)
	low, high := viz.Gradient(viz.ParseHex(m.theme.accentHex))
	out := d.render.Render(viz.Piano{
		Notes: shown, Now: now, Fall: fall, Lo: lo, Hi: hi,
		Width: width, Height: height, Low: low, High: high, Names: cfg.Names,
	})
	if !done && known < now+fall {
		// still transcribing this far: say so on the top line
		lines := strings.SplitN(out, "\n", 2)
		if len(lines) == 2 {
			lines[0] = lipgloss.PlaceHorizontal(width, lipgloss.Center, m.theme.dim.Render("listening for the notes…"))
			out = lines[0] + "\n" + lines[1]
		}
	}
	return out
}

// setPianoEnabled turns transcription on or off with the setting.
func (m *Model) setPianoEnabled(on bool) {
	m.cfg.Piano.Enabled = on
	if m.piano != nil {
		m.piano.SetEnabled(on)
	}
	if !on && m.vizStyle == "piano" {
		m.vizStyle = "bars"
	}
}
