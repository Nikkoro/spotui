# Basic Pitch's output_to_notes_polyphonic, copied with only numpy/scipy, to
# make goldens for the Go port.
import numpy as np, scipy.signal
MIDI_OFFSET, MAX_FREQ_IDX = 21, 87
def get_infered_onsets(onsets, frames, n_diff=2):
    diffs = []
    for n in range(1, n_diff + 1):
        fa = np.concatenate([np.zeros((n, frames.shape[1])), frames])
        diffs.append(fa[n:, :] - fa[:-n, :])
    fd = np.min(diffs, axis=0); fd[fd < 0] = 0; fd[:n_diff, :] = 0
    fd = np.max(onsets) * fd / np.max(fd)
    return np.max([onsets, fd], axis=0)
def notes(frames, onsets, onset_thresh=0.5, frame_thresh=0.3, min_note_len=11, infer_onsets=True, melodia_trick=True, energy_tol=11):
    n_frames = frames.shape[0]
    if infer_onsets: onsets = get_infered_onsets(onsets, frames)
    pk = np.zeros(onsets.shape); peaks = scipy.signal.argrelmax(onsets, axis=0); pk[peaks] = onsets[peaks]
    oi = np.where(pk >= onset_thresh); ot, of = oi[0][::-1], oi[1][::-1]
    re = frames.copy(); ev = []
    for s, f in zip(ot, of):
        if s >= n_frames - 1: continue
        i = s + 1; k = 0
        while i < n_frames - 1 and k < energy_tol:
            k = k + 1 if re[i, f] < frame_thresh else 0; i += 1
        i -= k
        if i - s <= min_note_len: continue
        re[s:i, f] = 0
        if f < MAX_FREQ_IDX: re[s:i, f + 1] = 0
        if f > 0: re[s:i, f - 1] = 0
        ev.append((int(s), int(i), int(f + MIDI_OFFSET), float(np.mean(frames[s:i, f]))))
    if melodia_trick:
        while np.max(re) > frame_thresh:
            im, f = np.unravel_index(np.argmax(re), re.shape); re[im, f] = 0
            i = im + 1; k = 0
            while i < n_frames - 1 and k < energy_tol:
                k = k + 1 if re[i, f] < frame_thresh else 0
                re[i, f] = 0
                if f < MAX_FREQ_IDX: re[i, f + 1] = 0
                if f > 0: re[i, f - 1] = 0
                i += 1
            ie = i - 1 - k
            i = im - 1; k = 0
            while i > 0 and k < energy_tol:
                k = k + 1 if re[i, f] < frame_thresh else 0
                re[i, f] = 0
                if f < MAX_FREQ_IDX: re[i, f + 1] = 0
                if f > 0: re[i, f - 1] = 0
                i -= 1
            ist = i + 1 + k
            if ie - ist <= min_note_len: continue
            ev.append((int(ist), int(ie), int(f + MIDI_OFFSET), float(np.mean(frames[ist:ie, f]))))
    return ev
