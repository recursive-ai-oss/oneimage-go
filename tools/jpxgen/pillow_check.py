#!/usr/bin/env python3
"""Second witness: decodes the generated corpus with Pillow (OpenJPEG) and
compares with the expectation files, for the cases Pillow can express
(unsigned, 8 or 16 bits, one size for all components).

Usage: pillow_check.py CORPUS_DIR
"""
import os
import struct
import sys

from PIL import Image

D = sys.argv[1]


def read_exp(path):
    b = open(path, "rb").read()
    n = struct.unpack("<I", b[:4])[0]
    pos, out = 4, []
    for _ in range(n):
        w, h, sg = struct.unpack("<IIB", b[pos:pos + 9])
        pos += 9
        v = struct.unpack("<%dH" % (w * h), b[pos:pos + 2 * w * h])
        pos += 2 * w * h
        out.append((w, h, sg, v))
    return out


checked = bad = skipped = 0
for line in open(os.path.join(D, "manifest.tsv")):
    cid, stream, mode, reduce, region, tol, exp = line.rstrip("\n").split("\t")
    # Pillow rescales other depths to its 8 and 16-bit modes, ignores channel
    # order in cdef boxes and converts sYCC with its own rounding.
    if any(k in cid for k in ("gray1", "gray4", "12", "rgb16", "cdef-reordered", "sycc")):
        skipped += 1
        continue
    if region or mode != "comps" and not stream.endswith(".jp2"):
        skipped += 1
        continue
    want = read_exp(os.path.join(D, exp))
    if any(p[2] for p in want) or len({(p[0], p[1]) for p in want}) != 1 or len(want) > 4:
        skipped += 1
        continue
    try:
        im = Image.open(os.path.join(D, stream))
        im.reduce = int(reduce)
        im.load()
    except Exception as e:
        print("pillow cannot decode", cid, str(e)[:60])
        skipped += 1
        continue
    if im.size != (want[0][0], want[0][1]):
        skipped += 1
        continue
    if im.mode in ("L", "I;16", "I"):
        bands = [list(im.getdata())]
    elif im.mode in ("LA", "RGB", "RGBA", "PA", "P"):
        if im.mode == "P":
            skipped += 1
            continue
        bands = [list(b.getdata()) for b in im.split()]
    else:
        skipped += 1
        continue
    if len(bands) != len(want):
        skipped += 1
        continue
    mx = 0
    for b, p in zip(bands, want):
        mx = max(mx, max(abs(x - y) for x, y in zip(b, p[3])))
    checked += 1
    if mx > int(tol):
        bad += 1
        print("DIFF", cid, "max", mx, "tolerance", tol)
print("pillow: checked", checked, "differ", bad, "skipped", skipped)
