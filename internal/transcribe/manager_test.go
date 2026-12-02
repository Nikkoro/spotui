package transcribe

import (
	"testing"
	"time"
)

func waitDone(t *testing.T, m *Manager, uri string) []Note {
	t.Helper()
	deadline := time.Now().Add(20 * time.Second)
	for time.Now().Before(deadline) {
		notes, _, done := m.Notes(uri, 0, time.Hour, nil)
		if done {
			return notes
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatal("transcription did not finish")
	return nil
}

func TestManagerTranscribesAndCaches(t *testing.T) {
	pcm := piece([]tone{{midi: 60, start: 0.3, dur: 0.6}, {midi: 67, start: 1.2, dur: 0.6}}, 3)
	opens := 0
	open := func() (Source, error) { opens++; return &sliceSource{pcm: pcm}, nil }
	dir := t.TempDir()
	m := NewManager(dir, Options{}, t.Logf)

	m.Loaded("spotify:track:abc", open)
	if notes, _, _ := m.Notes("spotify:track:abc", 0, time.Hour, nil); len(notes) != 0 || opens != 0 {
		t.Fatal("transcribed while off")
	}
	m.SetEnabled(true) // turning it on picks up the loaded track
	notes := waitDone(t, m, "spotify:track:abc")
	if len(notes) != 2 || notes[0].MIDI != 60 || notes[1].MIDI != 67 {
		t.Fatalf("notes %+v", notes)
	}
	m.Loaded("spotify:episode:e", open) // episodes are left alone
	if opens != 1 {
		t.Fatalf("opened %d decoders", opens)
	}

	// The writer runs after the notes are readable; give it a moment.
	time.Sleep(200 * time.Millisecond)
	m2 := NewManager(dir, Options{}, t.Logf)
	m2.SetEnabled(true)
	m2.Loaded("spotify:track:abc", open)
	cached := waitDone(t, m2, "spotify:track:abc")
	if opens != 1 || len(cached) != 2 || cached[1].MIDI != 67 || (cached[1].Start-notes[1].Start).Abs() > time.Millisecond {
		t.Fatalf("from the cache: %+v (decoders opened %d)", cached, opens)
	}
	// only the notes in the window
	if got, _, _ := m2.Notes("spotify:track:abc", time.Second, 1100*time.Millisecond, nil); len(got) != 0 {
		t.Fatalf("between the notes: %+v", got)
	}
}

func TestManagerKeepsAFewTracks(t *testing.T) {
	m := NewManager("", Options{}, t.Logf)
	for _, id := range []string{"a", "b", "c", "d", "e"} {
		m.Loaded("spotify:track:"+id, func() (Source, error) { return &sliceSource{}, nil })
	}
	if len(m.tracks) != keepTracks || m.tracks["spotify:track:a"] != nil {
		t.Fatalf("kept %d tracks", len(m.tracks))
	}
}
