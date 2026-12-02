#!/usr/bin/env python3
"""Writes 4-megapixel benchmark streams: BENCH_DIR/lossless.j2k and lossy.j2k, plus the source bench.ppm.

Usage: bench.py OPJ_BIN_DIR BENCH_DIR
The picture is synthetic (smooth gradients, waves and fixed-seed noise).
"""
import os
import subprocess
import sys

import numpy as np

OPJ, OUT = sys.argv[1], sys.argv[2]
os.makedirs(OUT, exist_ok=True)
W = H = 2048
rng = np.random.default_rng(12345)
yy, xx = np.mgrid[0:H, 0:W].astype(np.float32)
img = np.zeros((H, W, 3), np.float32)
for c in range(3):
    img[..., c] = (0.5 + 0.25 * np.sin(xx / (40 + 9 * c)) * np.cos(yy / (55 - 7 * c)) + 0.15 * ((xx + yy * (c + 1)) % 301) / 301
                   + 0.05 * rng.standard_normal((H, W)))
img = np.clip(img * 255 + 0.5, 0, 255).astype(np.uint8)
ppm = os.path.join(OUT, "bench.ppm")
with open(ppm, "wb") as f:
    f.write(b"P6\n%d %d\n255\n" % (W, H))
    f.write(img.tobytes())
for name, args in (("lossless", []), ("lossy", ["-I", "-r", "12"])):
    subprocess.run([os.path.join(OPJ, "opj_compress"), "-i", ppm, "-o", os.path.join(OUT, name + ".j2k")] + args,
                   check=True, capture_output=True)

print("done")
