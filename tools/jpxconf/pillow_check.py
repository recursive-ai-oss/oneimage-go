#!/usr/bin/env python3
"""Second witness for the conformance streams: Pillow (OpenJPEG) against the
expectation files written by witness.py, for 8-bit unsigned streams.

Usage: pillow_check.py CONF_DIR
"""
import os
import struct
import sys
import warnings

from PIL import Image

warnings.simplefilter("ignore")
D = sys.argv[1]
checked = bad = skipped = 0
for name in sorted(os.listdir(D)):
    if not name.endswith((".j2k", ".j2c")):
        continue
    stem = name.rsplit(".", 1)[0]
    p = os.path.join(D, "exp", stem + "-r0.exp")
    if not os.path.exists(p):
        continue
    b = open(p, "rb").read()
    n = struct.unpack("<I", b[:4])[0]
    pos, planes = 4, []
    for _ in range(n):
        w, h, sg = struct.unpack("<IIB", b[pos:pos + 9])
        pos += 9
        planes.append((w, h, sg, struct.unpack("<%dH" % (w * h), b[pos:pos + 2 * w * h])))
        pos += 2 * w * h
    try:
        im = Image.open(os.path.join(D, name))
        im.load()
    except Exception:
        skipped += 1
        continue
    if im.mode not in ("L", "RGB", "RGBA", "LA") or any(q[2] for q in planes) or im.size != planes[0][:2]:
        skipped += 1
        continue
    bands = [list(x.getdata()) for x in im.split()]
    if len(bands) != len(planes) or max(max(q[3]) for q in planes) > 255:
        skipped += 1
        continue
    mx = max(max(abs(x - y) for x, y in zip(a, q[3])) for a, q in zip(bands, planes))
    checked += 1
    if mx:
        bad += 1
        print("DIFF", stem, mx)
print("pillow: checked", checked, "differ", bad, "skipped", skipped)
