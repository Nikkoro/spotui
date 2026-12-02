package ui

import (
	"strings"
	"testing"
	"time"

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
