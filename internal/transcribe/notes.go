package transcribe

// Turning the model's activations into notes, as Basic Pitch does it
// (basic_pitch/note_creation.py, output_to_notes_polyphonic): onsets are
// peaks of the onset activation (plus ones inferred from jumps in the note
// activation); each runs on while the note activation stays above a
// threshold; then the "melodia trick" turns what energy is left into notes
// without a clear onset.

// NoteParams are the knobs of note creation; DefaultNoteParams are
// spotui's, BasicPitchNoteParams Basic Pitch's.
type NoteParams struct {
	OnsetThreshold float32 // an onset needs at least this
	FrameThreshold float32 // a note lasts while its activation stays above this
	MinFrames      int     // notes this short or shorter are dropped
	EnergyTol      int     // frames below the threshold that end a note
	InferOnsets    bool
	Melodia        bool
	MinKey, MaxKey int // key range kept, 0..Keys-1 (MaxKey 0: all)
}

// DefaultNoteParams: onset 0.5, frame 0.3, minimum length 58 ms (5
// frames), energy tolerance 11 frames, inferred onsets and the melodia
// trick on. Basic Pitch's own default length is 127.7 ms (11 frames;
// BasicPitchNoteParams), which drops the notes of fast passages: a note
// must be longer than MinFrames, so the shortest kept was 139 ms. 58 ms
// was its command line's default, and still is basic-pitch-ts's (#97).
var DefaultNoteParams = NoteParams{
	OnsetThreshold: 0.5, FrameThreshold: 0.3, MinFrames: 5, EnergyTol: 11,
	InferOnsets: true, Melodia: true,
}

// BasicPitchNoteParams are Basic Pitch's predict() defaults, which the
// goldens were made with.
var BasicPitchNoteParams = NoteParams{
	OnsetThreshold: 0.5, FrameThreshold: 0.3, MinFrames: 11, EnergyTol: 11,
	InferOnsets: true, Melodia: true,
}

// FrameNote is a note in frames of a matrix: [Start, End), key 0..87 (MIDI
// key+21), and its mean activation.
type FrameNote struct {
	Start, End int
	Key        int
	Amplitude  float32
}

// MIDI is the note's MIDI pitch.
func (n FrameNote) MIDI() int { return n.Key + lowestMIDI }

// decodeNotes finds the notes in note and onset activations of n frames
// (row-major, Keys a row). It changes neither slice; scratch may be nil or
// reused between calls.
func decodeNotes(note, onset []float32, n int, p NoteParams, scratch *decodeScratch) []FrameNote {
	if n < 3 {
		return nil
	}
	if scratch == nil {
		scratch = &decodeScratch{}
	}
	size := n * Keys
	on := grow(&scratch.onset, size)
	copy(on, onset[:size])
	energy := grow(&scratch.energy, size)
	copy(energy, note[:size])
	frames := note[:size]
	if p.MaxKey > 0 || p.MinKey > 0 {
		hi := p.MaxKey
		if hi <= 0 {
			hi = Keys - 1
		}
		for t := range n {
			for k := range Keys {
				if k < p.MinKey || k > hi {
					on[t*Keys+k] = 0
					energy[t*Keys+k] = 0
				}
			}
		}
		// Basic Pitch constrains in place, so amplitudes and inferred
		// onsets use the constrained activations too.
		frames = grow(&scratch.frames, size)
		copy(frames, energy)
	}
	if p.InferOnsets {
		inferOnsets(on, frames, n, scratch)
	}

	// onset peaks along time, strict local maxima (scipy argrelmax), over
	// the threshold, latest first and higher keys first within a frame
	var notes []FrameNote
	at := func(m []float32, t, k int) float32 { return m[t*Keys+k] }
	for t := n - 2; t >= 1; t-- {
		for k := Keys - 1; k >= 0; k-- {
			v := at(on, t, k)
			if v < p.OnsetThreshold || v <= at(on, t-1, k) || v <= at(on, t+1, k) {
				continue
			}
			if t >= n-1 {
				continue
			}
			i, below := t+1, 0
			for i < n-1 && below < p.EnergyTol {
				if at(energy, i, k) < p.FrameThreshold {
					below++
				} else {
					below = 0
				}
				i++
			}
			i -= below
			if i-t <= p.MinFrames {
				continue
			}
			clearBand(energy, t, i, k)
			notes = append(notes, FrameNote{Start: t, End: i, Key: k, Amplitude: mean(frames, t, i, k)})
		}
	}

	if p.Melodia {
		for {
			mi, mv := -1, p.FrameThreshold
			for i, v := range energy {
				if v > mv {
					mi, mv = i, v
				}
			}
			if mi < 0 {
				break
			}
			mid, k := mi/Keys, mi%Keys
			energy[mi] = 0

			i, below := mid+1, 0
			for i < n-1 && below < p.EnergyTol {
				if at(energy, i, k) < p.FrameThreshold {
					below++
				} else {
					below = 0
				}
				clearBand(energy, i, i+1, k)
				i++
			}
			end := i - 1 - below

			i, below = mid-1, 0
			for i > 0 && below < p.EnergyTol {
				if at(energy, i, k) < p.FrameThreshold {
					below++
				} else {
					below = 0
				}
				clearBand(energy, i, i+1, k)
				i--
			}
			start := i + 1 + below
			if end-start <= p.MinFrames {
				continue
			}
			notes = append(notes, FrameNote{Start: start, End: end, Key: k, Amplitude: mean(frames, start, end, k)})
		}
	}
	return notes
}

type decodeScratch struct {
	onset, energy, frames, diff []float32
}

func grow(b *[]float32, n int) []float32 {
	if cap(*b) < n {
		*b = make([]float32, n)
	}
	*b = (*b)[:n]
	return *b
}

// clearBand zeroes frames [t0, t1) of key k and its two neighbours.
func clearBand(m []float32, t0, t1, k int) {
	for t := t0; t < t1; t++ {
		row := m[t*Keys : (t+1)*Keys]
		row[k] = 0
		if k < Keys-1 {
			row[k+1] = 0
		}
		if k > 0 {
			row[k-1] = 0
		}
	}
}

func mean(m []float32, t0, t1, k int) float32 {
	if t1 <= t0 {
		return 0
	}
	var s float64
	for t := t0; t < t1; t++ {
		s += float64(m[t*Keys+k])
	}
	return float32(s / float64(t1-t0))
}

// inferOnsets adds onsets where the note activation jumps: the smaller of
// its rise over 1 and 2 frames, scaled to the onsets' peak, wherever that
// beats the predicted onset.
func inferOnsets(on, frames []float32, n int, scratch *decodeScratch) {
	diff := grow(&scratch.diff, n*Keys)
	var peakOn, peakDiff float32
	for _, v := range on {
		peakOn = max(peakOn, v)
	}
	for t := range n {
		for k := range Keys {
			d := float32(0)
			if t >= 2 {
				cur := frames[t*Keys+k]
				d = min(cur-frames[(t-1)*Keys+k], cur-frames[(t-2)*Keys+k])
				d = max(d, 0)
			}
			diff[t*Keys+k] = d
			peakDiff = max(peakDiff, d)
		}
	}
	if peakDiff == 0 {
		return
	}
	scale := peakOn / peakDiff
	for i, d := range diff {
		on[i] = max(on[i], d*scale)
	}
}
