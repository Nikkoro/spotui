# A NumPy reimplementation of Basic Pitch's nmp.onnx, op by op, to pin down
# exactly what the Go port has to do.
import numpy as np, onnx
from onnx import numpy_helper

import os
M = os.environ.get("BASIC_PITCH_ONNX", "/tmp/bp/x/basic_pitch/saved_models/icassp_2022/nmp.onnx")
_inits = {t.name: numpy_helper.to_array(t) for t in onnx.load(M).graph.initializer}
def W(suffix):
    hits = [v for k, v in _inits.items() if k.endswith(suffix)]
    assert len(hits) == 1, (suffix, len(hits))
    return hits[0].astype(np.float32)

KR, KI = W("const_fold_opt__655")[:, 0, 0], W("const_fold_opt__664")[:, 0, 0]  # (36,256)
LP = W("const_fold_opt__734")[0, 0, 0]                                           # (256,)
SCALE = W("model_1/cq_t2010v2_1/Sqrt;model_1/cq_t2010v2_1/Sqrt")[:, 0, 0]        # (309,)
BN_S, BN_B = W("FusedBatchNormV3")[0], W("FusedBatchNormV31")[0]

def conv1d(x, k, stride):  # valid cross-correlation, x (n,), k (m, 256)
    n = (len(x) - k.shape[1]) // stride + 1
    idx = np.arange(n)[:, None] * stride + np.arange(k.shape[1])[None, :]
    return x[idx] @ k.T  # (n, m)

def cqt(audio):
    x = audio.astype(np.float32)
    octaves = []
    for o in range(9):
        stride = 256 >> o
        xp = np.pad(x, 128, mode="reflect")
        re, im = conv1d(xp, KR, stride), conv1d(xp, KI, stride)   # (172,36)
        octaves.append((re, im))
        if o < 8:
            xz = np.pad(x, 127)
            x = conv1d(xz, LP[None, :], 2)[:, 0]
    re = np.concatenate([octaves[o][0] for o in range(8, -1, -1)], axis=1)[:, -309:]
    im = np.concatenate([octaves[o][1] for o in range(8, -1, -1)], axis=1)[:, -309:]
    re, im = re * SCALE, im * SCALE
    return np.sqrt(re * re + im * im)  # (172,309)

def norm_log(mag):
    db = 10 * np.log10(mag * mag + 1e-10)
    db = db - db.min()
    mx = db.max()
    return db / mx if mx != 0 else np.zeros_like(db)

SHIFTS = [-36, 0, 36, 57, 72, 84, 93, 101]
def harmonics(x):  # (172,309) -> (8,172,264)
    out = np.zeros((8, x.shape[0], 264), np.float32)
    for c, s in enumerate(SHIFTS):
        if s < 0:
            out[c, :, -s:] = x[:, : 264 + s]
        else:
            out[c, :, :] = x[:, s : s + 264] if s + 264 <= 309 else np.pad(x[:, s:], ((0, 0), (0, s + 264 - 309)))[:, :264]
    return out

def conv2d(x, k, b, stride_f=1, pads=(0, 0, 0, 0)):
    # x (C,T,F), k (O,C,kt,kf), pads (t0,f0,t1,f1); cross-correlation
    t0, f0, t1, f1 = pads
    xp = np.pad(x, ((0, 0), (t0, t1), (f0, f1)))
    C, T, F = xp.shape
    O, _, kt, kf = k.shape
    To = T - kt + 1
    Fo = (F - kf) // stride_f + 1
    out = np.zeros((O, To, Fo), np.float32)
    for i in range(kt):
        for j in range(kf):
            patch = xp[:, i : i + To, j : j + (Fo - 1) * stride_f + 1 : stride_f]  # (C,To,Fo)
            out += np.einsum("ctf,oc->otf", patch, k[:, :, i, j])
    return out + b[:, None, None]

sig = lambda z: 1 / (1 + np.exp(-z))
relu = lambda z: np.maximum(z, 0)

def model(audio):
    mag = cqt(audio)
    x = norm_log(mag) * BN_S + BN_B
    h = harmonics(x)
    onset1 = relu(conv2d(h, W("const_fold_opt__707"), W("model_1/conv2d_4/Conv2D"), 3, (2, 1, 2, 1)))
    c1 = relu(conv2d(h, W("const_fold_opt__727"), W("model_1/conv2d_1/Conv2D"), 1, (1, 19, 1, 19)))
    contour = sig(conv2d(c1, W("const_fold_opt__710"), W("contours-reduced/BiasAdd/ReadVariableOp"), 1, (2, 2, 2, 2)))
    n1 = relu(conv2d(contour, W("const_fold_opt__738"), W("conv2d_2/BiasAdd/ReadVariableOp"), 3, (3, 2, 3, 2)))
    note = sig(conv2d(n1, W("const_fold_opt__702"), W("conv2d_3/BiasAdd/ReadVariableOp"), 1, (3, 1, 3, 1)))
    onset = sig(conv2d(np.concatenate([note, onset1]), W("const_fold_opt__680"), W("conv2d_5/BiasAdd/ReadVariableOp"), 1, (1, 1, 1, 1)))
    return contour[0], note[0], onset[0]
