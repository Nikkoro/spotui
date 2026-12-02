package transcribe

import (
	"context"
	"errors"
	"io"
	"slices"
	"sort"
	"sync"
	"time"
)

// Note is a transcribed note in track time.
type Note struct {
	Start, End time.Duration
	MIDI       int     // 21 (A0) .. 108 (C8)
	Velocity   float32 // the mean activation, about 0.3..1
}

// Source is decoded audio: interleaved stereo float32 at 44.1 kHz, as
// go-librespot's decoders give it.
type Source interface {
	Read([]float32) (int, error)
}

// SourceRate and SourceChannels are what a Source delivers.
const (
	SourceRate     = 44100
	SourceChannels = 2
)

// Options tune a transcription.
type Options struct {
	Params  NoteParams
	Workers int // goroutines for the network (default 1)
}

// Transcription is a track being transcribed in the background, readable
// while it runs: notes are added in time order as the decoder gets ahead.
type Transcription struct {
	mu    sync.Mutex
	notes []Note // sorted by Start
	known time.Duration
	done  bool
	err   error
	// complete: the whole track was transcribed (not stopped, no error)
	complete bool

	cancel context.CancelFunc
	finish chan struct{}
}

// Window bookkeeping: each run of the network covers 172 frames; the
// middle keepFrames of them are kept, so every kept frame has at least
// edgeFrames of context on both sides (Basic Pitch keeps 142 of 172 too).
const (
	keepFrames = 142
	edgeFrames = (Frames - keepFrames) / 2 // 15
	hopSamples = keepFrames * Hop
	// notes are found over this many recent frames each time a window
	// arrives; older ones are final
	decodeSpan = 860 // 10 s
)

// FrameDuration is the time between frames.
const FrameDuration = time.Second * Hop / SampleRate

// Transcribe starts transcribing src in a goroutine. Cancel it with Stop.
func Transcribe(ctx context.Context, src Source, opt Options) *Transcription {
	ctx, cancel := context.WithCancel(ctx)
	t := &Transcription{cancel: cancel, finish: make(chan struct{})}
	go func() {
		defer close(t.finish)
		err := t.run(ctx, src, opt)
		t.mu.Lock()
		t.done = true
		t.complete = err == nil
		if err != nil && !errors.Is(err, context.Canceled) {
			t.err = err
		}
		t.mu.Unlock()
	}()
	return t
}

// Stop cancels the transcription and waits for it to end.
func (t *Transcription) Stop() {
	t.cancel()
	<-t.finish
}

// Known is how far into the track the notes are final, and whether the
// whole track is done (err is set if it stopped early).
func (t *Transcription) Known() (known time.Duration, done bool, err error) {
	t.mu.Lock()
	defer t.mu.Unlock()
	return t.known, t.done, t.err
}

// Notes appends to dst the notes sounding at some point in [from, to).
func (t *Transcription) Notes(from, to time.Duration, dst []Note) []Note {
	t.mu.Lock()
	defer t.mu.Unlock()
	// notes are sorted by start; a long note may start well before from
	const longest = 30 * time.Second
	i := sort.Search(len(t.notes), func(i int) bool { return t.notes[i].Start >= from-longest })
	for ; i < len(t.notes) && t.notes[i].Start < to; i++ {
		if t.notes[i].End > from {
			dst = append(dst, t.notes[i])
		}
	}
	return dst
}

// All returns a copy of every note so far.
func (t *Transcription) All() []Note {
	t.mu.Lock()
	defer t.mu.Unlock()
	return slices.Clone(t.notes)
}

func (t *Transcription) run(ctx context.Context, src Source, opt Options) error {
	m, err := New(opt.Workers)
	if err != nil {
		return err
	}
	if opt.Params == (NoteParams{}) {
		opt.Params = DefaultNoteParams
	}
	var (
		rs      halfband
		pcm     = make([]float32, 8192)
		mono    []float32
		samples = make([]float32, edgeFrames*Hop, 4*WindowSamples) // leading silence: frame 0 lands at sample 0
		note    []float32                                          // frames x Keys, the whole track
		onset   []float32
		frozen  int // notes starting before this frame are final
		scratch decodeScratch
	)
	window := func() error {
		out, err := m.Run(samples[:WindowSamples])
		if err != nil {
			return err
		}
		note = append(note, out.Note[edgeFrames*Keys:(edgeFrames+keepFrames)*Keys]...)
		onset = append(onset, out.Onset[edgeFrames*Keys:(edgeFrames+keepFrames)*Keys]...)
		samples = append(samples[:0], samples[hopSamples:]...)
		return nil
	}
	// decode finds notes in the recent frames and merges them in. final:
	// the track ended, everything is final.
	decode := func(final bool) {
		n := len(note) / Keys
		from := max(0, n-decodeSpan)
		found := decodeNotes(note[from*Keys:], onset[from*Keys:], n-from, opt.Params, &scratch)
		// what starts this close to the end may still change: an onset
		// needs a frame after it, a note its energy tolerance
		settle := n - (opt.Params.EnergyTol + opt.Params.MinFrames + 2)
		if final {
			settle = n
		}
		t.mu.Lock()
		defer t.mu.Unlock()
		keep := t.notes[:0]
		for _, nt := range t.notes {
			if frameOf(nt.Start) < frozen {
				keep = append(keep, nt)
			}
		}
		t.notes = keep
		limit := max(frozen, from+opt.Params.EnergyTol+opt.Params.MinFrames+2)
		if from == 0 {
			limit = frozen
		}
		for _, fn := range found {
			fn.Start, fn.End = fn.Start+from, fn.End+from
			if fn.Start < limit {
				continue // decided by an earlier pass, or too near this span's start
			}
			t.notes = append(t.notes, Note{
				Start: time.Duration(fn.Start) * FrameDuration, End: time.Duration(fn.End) * FrameDuration,
				MIDI: fn.MIDI(), Velocity: fn.Amplitude,
			})
		}
		sort.Slice(t.notes, func(i, j int) bool { return t.notes[i].Start < t.notes[j].Start })
		frozen = max(frozen, min(settle, from+decodeSpan/2))
		if final {
			frozen = n
		}
		t.known = time.Duration(max(settle, 0)) * FrameDuration
	}

	for {
		if err := ctx.Err(); err != nil {
			return err
		}
		k, rerr := src.Read(pcm)
		k -= k % SourceChannels
		mono = mono[:0]
		for i := 0; i < k; i += SourceChannels {
			mono = append(mono, (pcm[i]+pcm[i+1])*0.5)
		}
		samples = rs.process(samples, mono)
		for len(samples) >= WindowSamples {
			if err := window(); err != nil {
				return err
			}
			decode(false)
		}
		if rerr != nil {
			if !errors.Is(rerr, io.EOF) {
				return rerr
			}
			// the rest, padded with silence
			if len(samples) > edgeFrames*Hop {
				samples = append(samples, make([]float32, WindowSamples-len(samples))...)
				if err := window(); err != nil {
					return err
				}
			}
			if len(note) > 0 {
				decode(true)
			}
			return nil
		}
	}
}

func frameOf(d time.Duration) int {
	return int((d + FrameDuration/2) / FrameDuration)
}
