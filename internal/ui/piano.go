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
	return m
}

// pianoOn reports whether the piano view can show: turned on and wired.
func (m Model) pianoOn() bool {
	return m.piano != nil && m.cfg != nil && m.cfg.Piano.Enabled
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
	// what is heard: the player's position less the output's buffer
	now := time.Duration(m.position()-int64(m.vizDelayMs())) * time.Millisecond
	notes, known, done := m.piano.Notes(m.track.Uri, now-2*time.Second, now+8*time.Second, nil)

	shown := make([]viz.PianoNote, 0, len(notes))
	var sum, weight float64
	for _, n := range notes {
		if n.Velocity*100 < float32(cfg.MinVelocity) {
			continue
		}
		shown = append(shown, viz.PianoNote{Start: n.Start, End: n.End, MIDI: n.MIDI, Velocity: n.Velocity})
		d := (n.End - n.Start).Seconds()
		sum += float64(n.MIDI) * d
		weight += d
	}
	centre := 60
	if weight > 0 {
		centre = int(sum/weight + 0.5)
	}
	if cfg.Range == "full" {
		centre = 64
	}
	lo, hi, _ := viz.PianoKeys(width, centre)
	low, high := viz.Gradient(viz.ParseHex(m.theme.accentHex))
	out := viz.RenderPiano(viz.Piano{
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
