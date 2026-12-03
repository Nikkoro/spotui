package transcribe

import (
	"compress/gzip"
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"time"
)

// Manager transcribes the tracks the player loads (the one starting and
// the next one prefetched), keeps the last few in memory, and their notes
// on disk so a track is only ever transcribed once.
type Manager struct {
	dir     string // where notes are cached ("" to not cache)
	enabled atomic.Bool
	logf    func(format string, args ...any)

	mu     sync.Mutex
	tracks map[string]*managed
	order  []string // most recent last
	opt    Options
}

type managed struct {
	open   func() (Source, error)
	tr     *Transcription
	notes  []Note // from the cache, when tr is nil
	cached bool
}

// keepTracks is how many tracks stay in memory.
const keepTracks = 4

// cacheVersion changes when the model or note creation changes, so old
// cached notes are not used. bp2: notes from 58 ms, not 139 (#97).
const cacheVersion = "bp2"

// NewManager caches notes under dir (may be ""). It does nothing until
// SetEnabled(true).
func NewManager(dir string, opt Options, logf func(string, ...any)) *Manager {
	if logf == nil {
		logf = func(string, ...any) {}
	}
	return &Manager{dir: dir, opt: opt, logf: logf, tracks: map[string]*managed{}}
}

// SetEnabled starts or stops transcribing. Turning it on transcribes the
// tracks already loaded.
func (m *Manager) SetEnabled(on bool) {
	if m.enabled.Swap(on) == on {
		return
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	for uri, t := range m.tracks {
		if on {
			m.startLocked(uri, t)
		} else if t.tr != nil && !t.cached {
			t.tr.cancel()
			t.tr = nil
		}
	}
}

// Loaded is the player's hook: a stream for uri was loaded, and open
// gives a second decoder over it. It returns at once.
func (m *Manager) Loaded(uri string, open func() (Source, error)) {
	if !strings.HasPrefix(uri, "spotify:track:") {
		return // episodes have no notes to show
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	t, ok := m.tracks[uri]
	if !ok {
		t = &managed{}
		m.tracks[uri] = t
	}
	t.open = open
	m.touchLocked(uri)
	if m.enabled.Load() {
		m.startLocked(uri, t)
	}
}

func (m *Manager) touchLocked(uri string) {
	for i, u := range m.order {
		if u == uri {
			m.order = append(m.order[:i], m.order[i+1:]...)
			break
		}
	}
	m.order = append(m.order, uri)
	for len(m.order) > keepTracks {
		old := m.order[0]
		m.order = m.order[1:]
		if t := m.tracks[old]; t != nil && t.tr != nil {
			t.tr.cancel()
		}
		delete(m.tracks, old)
	}
}

func (m *Manager) startLocked(uri string, t *managed) {
	if t.cached || (t.tr != nil) {
		return
	}
	if notes, ok := m.readCache(uri); ok {
		t.notes, t.cached = notes, true
		return
	}
	if t.open == nil {
		return
	}
	src, err := t.open()
	if err != nil {
		m.logf("transcribe: %s: opening a decoder: %v", uri, err)
		return
	}
	started := time.Now()
	tr := Transcribe(context.Background(), src, m.opt)
	t.tr = tr
	go func() {
		<-tr.finish
		_, done, err := tr.Known()
		if err != nil {
			m.logf("transcribe: %s: %v", uri, err)
			return
		}
		tr.mu.Lock()
		complete := tr.complete
		tr.mu.Unlock()
		if done && complete {
			notes := tr.All()
			m.logf("transcribe: %s: %d notes in %v", uri, len(notes), time.Since(started).Round(time.Millisecond))
			m.writeCache(uri, notes)
		}
	}()
}

// Notes appends the notes of uri sounding in [from, to) and says how far
// they are known (the whole track once done).
func (m *Manager) Notes(uri string, from, to time.Duration, dst []Note) ([]Note, time.Duration, bool) {
	m.mu.Lock()
	t := m.tracks[uri]
	m.mu.Unlock()
	switch {
	case t == nil:
		return dst, 0, false
	case t.cached:
		for _, n := range t.notes {
			if n.Start < to && n.End > from {
				dst = append(dst, n)
			}
		}
		return dst, time.Duration(1<<62 - 1), true
	case t.tr != nil:
		known, done, _ := t.tr.Known()
		return t.tr.Notes(from, to, dst), known, done
	}
	return dst, 0, false
}

// The cache: one gzipped JSON file per track, a list of
// [start ms, end ms, MIDI, velocity x 100].
func (m *Manager) cachePath(uri string) string {
	if m.dir == "" {
		return ""
	}
	id := uri[strings.LastIndex(uri, ":")+1:]
	return filepath.Join(m.dir, cacheVersion+"-"+id+".json.gz")
}

func (m *Manager) readCache(uri string) ([]Note, bool) {
	p := m.cachePath(uri)
	if p == "" {
		return nil, false
	}
	f, err := os.Open(p)
	if err != nil {
		return nil, false
	}
	defer f.Close()
	zr, err := gzip.NewReader(f)
	if err != nil {
		return nil, false
	}
	var rows [][4]int64
	if err := json.NewDecoder(zr).Decode(&rows); err != nil {
		return nil, false
	}
	notes := make([]Note, len(rows))
	for i, r := range rows {
		notes[i] = Note{Start: time.Duration(r[0]) * time.Millisecond, End: time.Duration(r[1]) * time.Millisecond,
			MIDI: int(r[2]), Velocity: float32(r[3]) / 100}
	}
	return notes, true
}

func (m *Manager) writeCache(uri string, notes []Note) {
	p := m.cachePath(uri)
	if p == "" {
		return
	}
	rows := make([][4]int64, len(notes))
	for i, n := range notes {
		rows[i] = [4]int64{n.Start.Milliseconds(), n.End.Milliseconds(), int64(n.MIDI), int64(n.Velocity*100 + 0.5)}
	}
	if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
		m.logf("transcribe: cache: %v", err)
		return
	}
	tmp := p + ".tmp"
	f, err := os.Create(tmp)
	if err != nil {
		m.logf("transcribe: cache: %v", err)
		return
	}
	zw := gzip.NewWriter(f)
	err = json.NewEncoder(zw).Encode(rows)
	if cerr := zw.Close(); err == nil {
		err = cerr
	}
	if cerr := f.Close(); err == nil {
		err = cerr
	}
	if err == nil {
		err = os.Rename(tmp, p)
	}
	if err != nil {
		os.Remove(tmp)
		m.logf("transcribe: cache: %v", err)
	}
}

// Put sets the notes of uri as if they came from the cache (previews,
// tests).
func (m *Manager) Put(uri string, notes []Note) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.tracks[uri] = &managed{notes: notes, cached: true}
	m.touchLocked(uri)
}
