#!/usr/bin/env python3
"""Export Basic Pitch's model for internal/transcribe.

Writes the model's constants (internal/transcribe/basicpitch.bin) and the
golden outputs the Go tests compare against (internal/transcribe/testdata).

    pip install onnx onnxruntime numpy
    pip download basic-pitch==0.4.0 --no-deps -d /tmp/bp
    python3 -m zipfile -e /tmp/bp/basic_pitch-0.4.0-py2.py3-none-any.whl /tmp/bp/x
    python3 tools/basicpitch/export.py /tmp/bp/x/basic_pitch/saved_models/icassp_2022/nmp.onnx

The model is Spotify's, Apache-2.0 (third_party/basic-pitch/LICENSE, NOTICE).
reference.py is the same network in NumPy, op by op, matching onnxruntime to
about 1e-3; the Go code follows it.
"""
import gzip, os, struct, sys
import numpy as np

HERE = os.path.dirname(os.path.abspath(__file__))
ROOT = os.path.abspath(os.path.join(HERE, "..", ".."))
OUT = os.path.join(ROOT, "internal", "transcribe")

def tensors(ref):
    W = ref.W
    return {
        "cqt.re": ref.KR, "cqt.im": ref.KI, "cqt.lowpass": ref.LP, "cqt.scale": ref.SCALE,
        "bn.scale": np.array([ref.BN_S], np.float32), "bn.bias": np.array([ref.BN_B], np.float32),
        "onset1.w": W("const_fold_opt__707"), "onset1.b": W("model_1/conv2d_4/Conv2D"),
        "contour1.w": W("const_fold_opt__727"), "contour1.b": W("model_1/conv2d_1/Conv2D"),
        "contour2.w": W("const_fold_opt__710"), "contour2.b": W("contours-reduced/BiasAdd/ReadVariableOp"),
        "note1.w": W("const_fold_opt__738"), "note1.b": W("conv2d_2/BiasAdd/ReadVariableOp"),
        "note2.w": W("const_fold_opt__702"), "note2.b": W("conv2d_3/BiasAdd/ReadVariableOp"),
        "onset2.w": W("const_fold_opt__680"), "onset2.b": W("conv2d_5/BiasAdd/ReadVariableOp"),
    }

def write_weights(path, ts):
    with open(path, "wb") as f:
        f.write(b"BPW1" + struct.pack("<I", len(ts)))
        for name, a in ts.items():
            a = np.ascontiguousarray(a, np.float32)
            n = name.encode()
            f.write(struct.pack("<I", len(n)) + n + struct.pack("<I", a.ndim))
            f.write(struct.pack("<%di" % a.ndim, *a.shape))
            f.write(a.astype("<f4").tobytes())

# The test signals, built the same way in Go (testsignals_test.go).
N, SR = 43844, 22050
def signals():
    t = np.arange(N, dtype=np.float64) / SR
    chord = sum(0.3 * np.sin(2 * np.pi * f * t) for f in (261.6256, 329.6276, 391.9954))
    sweep = 0.5 * np.sin(2 * np.pi * (55 * t + 400 * t * t))
    # a melody of four notes, half a second each, with a decay
    mel = np.zeros(N)
    for i, f in enumerate((440.0, 493.8833, 523.2511, 659.2551)):
        a, b = int(i * 0.5 * SR), min(N, int((i + 1) * 0.5 * SR))
        tt = np.arange(b - a) / SR
        mel[a:b] = 0.4 * np.exp(-3 * tt) * (np.sin(2 * np.pi * f * tt) + 0.3 * np.sin(4 * np.pi * f * tt))
    # deterministic noise: a 32-bit LCG, uniform in [-0.1, 0.1)
    s, noise = 12345, np.zeros(N)
    for i in range(N):
        s = (1664525 * s + 1013904223) & 0xFFFFFFFF
        noise[i] = (s / 2**32 - 0.5) * 0.2
    return {"chord": chord, "sweep": sweep, "melody": mel, "noise": noise}

def main():
    import onnxruntime as ort
    model = sys.argv[1] if len(sys.argv) > 1 else "/tmp/bp/x/basic_pitch/saved_models/icassp_2022/nmp.onnx"
    os.environ["BASIC_PITCH_ONNX"] = model
    sys.path.insert(0, HERE)
    import reference as ref
    write_weights(os.path.join(OUT, "basicpitch.bin"), tensors(ref))
    s = ort.InferenceSession(model, providers=["CPUExecutionProvider"])
    name = s.get_inputs()[0].name
    for k, a in signals().items():
        a = a.astype(np.float32)
        out = dict(zip([o.name for o in s.get_outputs()], s.run(None, {name: a[None, :, None]})))
        contour = out["StatefulPartitionedCall:0"][0]
        note = out["StatefulPartitionedCall:1"][0]
        onset = out["StatefulPartitionedCall:2"][0]
        # note and onset whole; contour every 4th bin to keep the files small
        blob = np.concatenate([note.ravel(), onset.ravel(), contour[:, ::4].ravel()]).astype("<f4")
        with open(os.path.join(OUT, "testdata", k + ".f32.gz"), "wb") as raw:
            with gzip.GzipFile(fileobj=raw, mode="wb", mtime=0) as f:  # reproducible bytes
                f.write(blob.tobytes())
        # notes from the same activations, by Basic Pitch's own algorithm,
        # with the defaults and with a lower bar that finds more
        import json, notes_reference
        ev = {"default": notes_reference.notes(note.astype(np.float64), onset.astype(np.float64)),
              "loose": notes_reference.notes(note.astype(np.float64), onset.astype(np.float64), 0.3, 0.2, 5)}
        with open(os.path.join(OUT, "testdata", k + ".notes.json"), "w") as f:
            json.dump(ev, f)
        print(k, "note max %.2f, %d notes" % (note.max(), len(ev["default"])))

if __name__ == "__main__":
    main()
