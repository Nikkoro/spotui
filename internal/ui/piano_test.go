package ui

import (
	"strings"
	"testing"
	"time"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/devgianlu/go-librespot/daemon"

	"github.com/Nikkoro/spotui/internal/transcribe"
)

func TestPianoView(t *testing.T) {
	m := remoteModel(t)
	m.track = &daemon.ApiTrack{Uri: "spotify:track:p", Name: "Paper Keys", Duration: 200000}
	m.vizStyle = "piano"
	if out := m.viewPiano(80, 10); !strings.Contains(out, "Piano view") {
		t.Fatalf("off: %q", out)
	}
	mgr := transcribe.NewManager("", transcribe.Options{}, nil)
	mgr.Put("spotify:track:p", []transcribe.Note{
		{Start: 9 * time.Second, End: 11 * time.Second, MIDI: 60, Velocity: 0.9},
		{Start: 10500 * time.Millisecond, End: 11 * time.Second, MIDI: 67, Velocity: 0.2}, // quiet: hidden
	})
	m = m.WithPiano(mgr)
	m.setPianoEnabled(true)
	m.cfg.Visualizer.DelayMs = 0
	m.paused = true
	m.setPosition(10000)
	out := m.viewPiano(80, 10)
	if strings.Count(out, "\n") != 9 || !strings.Contains(out, "▀") && !strings.Contains(out, "▄") && !strings.Contains(out, "█") {
		t.Fatalf("view:\n%s", out)
	}
	// turning it off falls back to bars
	m.setPianoEnabled(false)
	if m.vizStyle != "bars" {
		t.Errorf("style %q after turning the piano off", m.vizStyle)
	}
	m.track = &daemon.ApiTrack{Uri: "spotify:episode:e"}
	m.setPianoEnabled(true)
	if out := m.viewPiano(80, 10); !strings.Contains(out, "episodes") {
		t.Errorf("episode: %q", out)
	}
}

func TestPianoClock(t *testing.T) {
	ms := time.Millisecond
	var c pianoClock
	frame := 1.0 / 60
	c.step(10*time.Second, "a", true, frame)
	if c.now != 10*time.Second {
		t.Fatalf("first step: %v", c.now)
	}
	// the player's position snaps 40 ms back: the clock slows, never steps back
	target := 10*time.Second - 40*ms
	prev := c.now
	for range 30 {
		target += time.Duration(frame * float64(time.Second))
		c.step(target, "a", true, frame)
		if c.now < prev {
			t.Fatalf("stepped back: %v after %v", c.now, prev)
		}
		prev = c.now
	}
	if d := c.now - target; d > 5*ms || d < -5*ms {
		t.Errorf("not eased in after half a second: %v off", d)
	}
	// 40 ms forward: caught up smoothly, not at once
	target += 40 * ms
	before := c.now
	c.step(target, "a", true, frame)
	if jump := c.now - before; jump > 30*ms {
		t.Errorf("jumped %v in one frame", jump)
	}
	// a seek, a skip and a pause put it right at once
	c.step(target+5*time.Second, "a", true, frame)
	if c.now != target+5*time.Second {
		t.Errorf("seek: %v", c.now)
	}
	c.step(time.Second, "b", true, frame)
	if c.now != time.Second {
		t.Errorf("skip: %v", c.now)
	}
	c.step(1200*ms, "b", false, frame)
	if c.now != 1200*ms {
		t.Errorf("paused: %v", c.now)
	}
}

func TestPianoSteadyCentre(t *testing.T) {
	var d pianoDraw
	if c := d.steadyCentre("a", 60, true); c != 60 {
		t.Fatalf("first: %d", c)
	}
	// small drifts either way keep the keyboard still
	for _, want := range []int{61, 63, 58, 57, 62} {
		if c := d.steadyCentre("a", want, true); c != 60 {
			t.Errorf("drift to %d moved the keyboard to %d", want, c)
		}
	}
	if c := d.steadyCentre("a", 50, false); c != 60 {
		t.Errorf("no notes moved it to %d", c)
	}
	if c := d.steadyCentre("a", 67, true); c != 67 {
		t.Errorf("a big move was held at %d", c)
	}
	if c := d.steadyCentre("b", 66, true); c != 66 {
		t.Errorf("a new track kept %d", c)
	}
}

// V goes round every style, bars included, with the piano on or off.
func TestVizStyleCycle(t *testing.T) {
	m := remoteModel(t)
	m = m.WithPiano(transcribe.NewManager("", transcribe.Options{}, nil))
	for _, on := range []bool{true, false} {
		m.setPianoEnabled(on)
		m.vizStyle = "bars"
		want := []string{"mirror", "wave", "bars"}
		if on {
			want = []string{"mirror", "wave", "piano", "bars"}
		}
		for _, w := range want {
			next, _ := m.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{'V'}})
			m = next.(Model)
			if m.vizStyle != w {
				t.Fatalf("piano %v: V gave %q, want %q", on, m.vizStyle, w)
			}
		}
	}
}
