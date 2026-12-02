#!/usr/bin/env python3
"""Writes witness decodes of the fetched conformance streams.

Usage: witness.py OPJ_BIN_DIR CONF_DIR

For each stream in CONF_DIR it runs opj_decompress (a black box) at
reductions 0, 1 and 2 and writes CONF_DIR/exp/NAME-rK.exp in the format
readExp in jpx_test.go reads. The output of the witness is data; its source
is never consulted.
"""
import os
import struct
import subprocess
import sys
import tempfile

OPJ, CONF = sys.argv[1], sys.argv[2]
os.makedirs(os.path.join(CONF, "exp"), exist_ok=True)


def read_pgx(path):
    data = open(path, "rb").read()
    nl = data.index(b"\n")
    hdr = data[:nl].split()
    signed = hdr[2] == b"-"
    depth, w, h = int(hdr[3]), int(hdr[4]), int(hdr[5])
    body = data[nl + 1:]
    n = w * h
    if depth <= 8:
        vals = list(body[:n])
        if signed:
            vals = [v - 256 if v > 127 else v for v in vals]
    else:
        vals = list(struct.unpack((">%dh" if signed else ">%dH") % n, body[:2 * n]))
    return w, h, signed, vals


def codestream_of(path):
    """Returns the contiguous codestream box payload of a JP2 file."""
    d = open(path, "rb").read()
    pos = 0
    while pos + 8 <= len(d):
        n, t = struct.unpack(">I4s", d[pos:pos + 8])
        hdr = 8
        if n == 1:
            n = struct.unpack(">Q", d[pos + 8:pos + 16])[0]
            hdr = 16
        if n == 0:
            n = len(d) - pos
        if t == b"jp2c":
            return d[pos + hdr:pos + n]
        pos += n
    return None


# The witness applies embedded ICC profiles and converts sYCC; for JP2 files
# the bare codestream is decoded as well (NAME-cs-rK.exp) to pin the planes as coded.
jobs = []
for name in sorted(os.listdir(CONF)):
    if not name.endswith((".j2k", ".j2c", ".jp2")):
        continue
    stem = name.rsplit(".", 1)[0]
    jobs.append((stem, os.path.join(CONF, name)))
    if name.endswith(".jp2"):
        cs = codestream_of(os.path.join(CONF, name))
        if cs:
            p = os.path.join(CONF, "exp", stem + "-cs.j2k")
            open(p, "wb").write(cs)
            jobs.append((stem + "-cs", p))
for stem, path in jobs:
    for red in (0, 1, 2):
        with tempfile.TemporaryDirectory() as tmp:
            r = subprocess.run([os.path.join(OPJ, "opj_decompress"), "-i", path,
                                "-o", os.path.join(tmp, "d.pgx"), "-r", str(red)], capture_output=True, text=True)
            files = sorted((f for f in os.listdir(tmp) if f.endswith(".pgx")), key=lambda f: (len(f), f))
            if r.returncode != 0 or not files:
                print("FAIL", stem, red)
                continue
            planes = [read_pgx(os.path.join(tmp, f)) for f in files]
        with open(os.path.join(CONF, "exp", "%s-r%d.exp" % (stem, red)), "wb") as f:
            f.write(struct.pack("<I", len(planes)))
            for w, h, sg, vals in planes:
                f.write(struct.pack("<IIB", w, h, 1 if sg else 0))
                off = 32768 if sg else 0
                f.write(struct.pack("<%dH" % len(vals), *[v + off for v in vals]))
print("done")
