#!/usr/bin/env python3
"""Generates the JPEG 2000 test corpus under internal/jpx/testdata/gen.

Usage: gen.py OPJ_BIN_DIR OUT_DIR

Every source image is synthetic (formulas and a fixed linear-congruential
generator), so the streams and expectations are CC0. Streams are written by
opj_compress, expectations by opj_decompress; both are run as black boxes.
Neither the source nor the headers of that program are consulted.

Output per case: NAME.j2k or NAME.jp2, and NAME.exp (see readExp in
jpx_test.go), plus a manifest line in manifest.tsv:
  id  stream  mode  reduce  region  tolerance_8bit  exp
"""
import os
import shutil
import struct
import subprocess
import sys
import tempfile

OPJ = sys.argv[1]
OUT = sys.argv[2]
os.makedirs(OUT, exist_ok=True)


def lcg(seed):
    s = seed & 0xFFFFFFFF
    while True:
        s = (s * 1664525 + 1013904223) & 0xFFFFFFFF
        yield s >> 8


def make_plane(w, h, depth, signed, seed, comp):
    """A natural-looking plane: gradient, waves, an edge and noise."""
    r = lcg(seed * 7 + comp)
    mx = (1 << depth) - 1
    vals = []
    for y in range(h):
        for x in range(w):
            v = 0.45 + 0.25 * ((x * (comp + 1) + y) % 97) / 97.0
            v += 0.15 * (1 if ((x // 9 + y // 7 + comp) % 2) else -1) * 0.5
            if (x - w // 2) ** 2 + (y - h // 2) ** 2 < (min(w, h) // 3) ** 2:
                v += 0.2
            v += ((next(r) % 1000) / 1000.0 - 0.5) * 0.06
            v = min(max(v, 0.0), 1.0)
            vals.append(int(v * mx + 0.5))
    if signed:
        vals = [v - (1 << (depth - 1)) for v in vals]
    return vals


def pack(vals, depth, signed):
    if depth <= 8:
        return bytes(v & 0xFF for v in vals)
    return b"".join(struct.pack(">H", v & 0xFFFF) for v in vals)


def write_raw(path, w, h, comps):
    """comps: list of (dx, dy, depth, signed). Returns -F argument."""
    spec = []
    data = b""
    for i, (dx, dy, d, sg) in enumerate(comps):
        cw, ch = -(-w // dx), -(-h // dy)
        data += pack(make_plane(cw, ch, d, sg, 1 + i, i), d, sg)
        spec.append((dx, dy, d, sg))
    with open(path, "wb") as f:
        f.write(data)
    d0, s0 = comps[0][2], comps[0][3]
    sub = ":".join("%dx%d" % (c[0], c[1]) for c in comps)
    if all(c[0] == 1 and c[1] == 1 for c in comps):
        return "%d,%d,%d,%d,%s" % (w, h, len(comps), d0, "s" if s0 else "u")
    return "%d,%d,%d,%d,%s@%s" % (w, h, len(comps), d0, "s" if s0 else "u", sub)


def read_pgx(path):  # returns w, h, signed, values
    with open(path, "rb") as f:
        data = f.read()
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
        fmt = (">%dh" if signed else ">%dH") % n
        vals = list(struct.unpack(fmt, body[:2 * n]))
    return w, h, signed, vals


def run(cmd):
    r = subprocess.run(cmd, capture_output=True, text=True)
    return r


def box(typ, payload):
    return struct.pack(">I", 8 + len(payload)) + typ + payload


def jp2(codestream, w, h, nc, bpc, colr, extra=b""):
    ftyp = box(b"ftyp", b"jp2 " + struct.pack(">I", 0) + b"jp2 ")
    ihdr = box(b"ihdr", struct.pack(">IIHBBBB", h, w, nc, bpc, 7, 0, 0))
    jp2h = box(b"jp2h", ihdr + colr + extra)
    return box(b"jP  ", b"\r\n\x87\n") + ftyp + jp2h + box(b"jp2c", codestream)


def colr_enum(cs):
    return box(b"colr", struct.pack(">BBBI", 1, 0, 0, cs))


manifest = []


def expectation(stream, expname, extra=(), tmp=None):
    """Decodes with opj_decompress and writes the expectation file."""
    base = os.path.join(tmp, "dec.pgx")
    for f in os.listdir(tmp):
        if f.startswith("dec"):
            os.remove(os.path.join(tmp, f))
    r = run([os.path.join(OPJ, "opj_decompress"), "-i", stream, "-o", base] + list(extra))
    if r.returncode != 0:
        return False, r.stdout + r.stderr
    files = sorted(f for f in os.listdir(tmp) if f.startswith("dec") and f.endswith(".pgx"))
    if not files:
        return False, "no output"
    # dec.pgx (single component) or dec_0.pgx, dec_1.pgx ...
    files.sort(key=lambda f: (len(f), f))
    planes = [read_pgx(os.path.join(tmp, f)) for f in files]
    with open(os.path.join(OUT, expname), "wb") as f:
        f.write(struct.pack("<I", len(planes)))
        for w, h, sg, vals in planes:
            f.write(struct.pack("<IIB", w, h, 1 if sg else 0))
            off = 32768 if sg else 0
            f.write(struct.pack("<%dH" % len(vals), *[v + off for v in vals]))
    return True, ""


def case(name, w, h, comps, args, tol=0, reduces=(), regions=(), wrap=False):
    with tempfile.TemporaryDirectory() as tmp:
        raw = os.path.join(tmp, "in.raw")
        fa = write_raw(raw, w, h, comps)
        stream = os.path.join(OUT, name + ".j2k")
        r = run([os.path.join(OPJ, "opj_compress"), "-i", raw, "-o", stream, "-F", fa] + args)
        if r.returncode != 0 or not os.path.exists(stream):
            print("SKIP", name, (r.stdout + r.stderr).strip()[:100])
            return
        if wrap:
            # A 3-component stream with subsampled chroma and no colour box is
            # taken for sYCC by the witness; declaring sRGB keeps the planes as coded.
            shutil.move(stream, os.path.join(tmp, "cs.j2k"))
            stream = os.path.join(OUT, name + ".jp2")
            with open(os.path.join(tmp, "cs.j2k"), "rb") as f:
                open(stream, "wb").write(jp2(f.read(), w, h, len(comps), 7, colr_enum(16)))
        ok, msg = expectation(stream, name + ".exp", tmp=tmp)
        if not ok:
            print("NOEXP", name, msg[-300:])
            os.remove(stream)
            return
        ext = ".jp2" if wrap else ".j2k"
        manifest.append((name, name + ext, "comps", 0, "", tol, name + ".exp"))
        for rd in reduces:
            ok, msg = expectation(stream, "%s-r%d.exp" % (name, rd), ["-r", str(rd)], tmp)
            if ok:
                manifest.append(("%s-r%d" % (name, rd), name + ext, "comps", rd, "", tol, "%s-r%d.exp" % (name, rd)))
        for (x0, y0, x1, y1) in regions:
            ok, msg = expectation(stream, "%s-d%d.exp" % (name, x0), ["-d", "%d,%d,%d,%d" % (x0, y0, x1, y1)], tmp)
            if ok:
                manifest.append(("%s-d%d" % (name, x0), name + ext, "comps", 0, "%d,%d,%d,%d" % (x0, y0, x1, y1), tol,
                                 "%s-d%d.exp" % (name, x0)))
        return stream


G8 = [(1, 1, 8, False)]
RGB8 = [(1, 1, 8, False)] * 3
W, H = 77, 61

# Reversible, every shape of sample.
case("gray8", W, H, G8, [], reduces=(1, 2, 5), regions=((10, 7, 50, 40),))
case("rgb8", W, H, RGB8, [], reduces=(1, 3), regions=((3, 9, 70, 33),))
case("rgb8-nomct", W, H, RGB8, ["-mct", "0"])
case("rgba8", W, H, RGB8 + [(1, 1, 8, False)], [])
case("gray1", 40, 30, [(1, 1, 1, False)], ["-n", "2"])
case("gray4", 40, 30, [(1, 1, 4, False)], ["-n", "3"])
case("gray12", W, H, [(1, 1, 12, False)], [], reduces=(1,))
case("gray16", W, H, [(1, 1, 16, False)], [])
case("rgb12", W, H, [(1, 1, 12, False)] * 3, [])
case("rgb16", W, H, [(1, 1, 16, False)] * 3, [])
case("gray8s", W, H, [(1, 1, 8, True)], [])
case("gray12s", W, H, [(1, 1, 12, True)], [])
case("gray16s", W, H, [(1, 1, 16, True)], [])
case("rgb8s", W, H, [(1, 1, 8, True)] * 3, [])
case("gray8-tiny", 1, 1, G8, ["-n", "1"])
case("gray8-narrow", 3, 70, G8, ["-n", "2"])
case("gray8-1res", W, H, G8, ["-n", "1"])
case("gray8-nres3", W, H, G8, ["-n", "3"], reduces=(1, 2))

# Progression orders, with several layers, precincts and tiles so the order matters.
for p in ("LRCP", "RLCP", "RPCL", "PCRL", "CPRL"):
    case("prog-" + p.lower(), W, H, RGB8, ["-p", p, "-r", "12,4,1", "-c", "[32,32],[16,16]", "-n", "4"])
    case("prog-%s-tiles" % p.lower(), W, H, RGB8, ["-p", p, "-t", "40,32", "-c", "[32,32],[16,16]", "-n", "4", "-r", "8,1"])

# Tiles, tile-parts, image and tile offsets.
case("tiles-32", W, H, RGB8, ["-t", "32,32"], reduces=(1,), regions=((20, 20, 60, 50),))
case("tiles-odd", W, H, G8, ["-t", "25,19", "-n", "3"])
case("tileparts-r", W, H, RGB8, ["-t", "40,32", "-TP", "R", "-n", "4"])
case("tileparts-l", W, H, RGB8, ["-t", "40,32", "-TP", "L", "-r", "6,3,1"])
case("tileparts-c", W, H, RGB8, ["-t", "40,32", "-TP", "C"])
case("tlm-plt", W, H, G8, ["-t", "40,32", "-TLM", "-PLT"])
case("offset-image", W, H, RGB8, ["-d", "13,7", "-t", "40,32", "-T", "5,3"])
case("offset-image-notile", W, H, G8, ["-d", "5,3", "-n", "4"], reduces=(1, 2), regions=((15, 10, 50, 40),))

# Precincts and layers.
case("precincts", 150, 110, RGB8, ["-c", "[64,64],[32,32],[16,16]", "-b", "16,16", "-n", "4"])
case("precincts-tiny", W, H, G8, ["-c", "[8,8]", "-b", "4,4", "-n", "3"])
case("layers", W, H, RGB8, ["-r", "40,20,10,5,1"])
case("layers-q", W, H, G8, ["-q", "25,35,45"], tol=0)

# Code-block sizes and styles.
for cb in ("4,4", "8,32", "32,8", "64,16", "16,64", "64,64", "32,32"):
    case("cblk-" + cb.replace(",", "x"), W, H, G8, ["-b", cb])
for m in (1, 2, 4, 8, 16, 32, 3, 5, 9, 17, 33, 6, 12, 20, 36, 7, 21, 63, 61, 31, 47, 57):
    case("style-%d" % m, W, H, G8, ["-M", str(m)], reduces=(1,) if m in (1, 63, 4) else ())
case("style-63-rgb-tiles", W, H, RGB8, ["-M", "63", "-t", "40,32", "-r", "10,1"])
case("style-1-12bit", W, H, [(1, 1, 12, False)], ["-M", "1", "-r", "4,1"])

# SOP, EPH.
case("sop", W, H, RGB8, ["-SOP"])
case("eph", W, H, RGB8, ["-EPH"])
case("sop-eph-layers", W, H, RGB8, ["-SOP", "-EPH", "-r", "9,3,1", "-t", "40,32"])

# Progression order changes.
case("poc", W, H, RGB8, ["-POC", "T0=0,0,1,3,3,RLCP/T0=0,0,1,5,3,CPRL", "-n", "5"])

# Region of interest by maxshift.
case("roi", W, H, G8, ["-ROI", "c=0,U=11"])
case("roi-rgb-lossy", W, H, RGB8, ["-ROI", "c=1,U=7", "-I", "-r", "10"], tol=1)

# A very wide image: 256 components.
case("comps-256", 8, 8, [(1, 1, 8, False)] * 256, ["-mct", "0", "-n", "2"])

# Subsampled components.
case("sub-420", W, H, [(1, 1, 8, False), (2, 2, 8, False), (2, 2, 8, False), (1, 1, 8, False)], ["-mct", "0"], wrap=True)
case("sub-422", W, H, [(1, 1, 8, False), (2, 1, 8, False), (2, 1, 8, False), (1, 1, 8, False)], ["-mct", "0", "-t", "40,32"], wrap=True)
case("sub-odd", 31, 29, [(1, 1, 8, False), (2, 2, 8, False), (3, 3, 8, False)], ["-mct", "0", "-n", "3"], wrap=True)
case("sub-siz", W, H, G8, ["-s", "2,2"])
case("sub-mixed-depth", W, H, [(1, 1, 8, False), (1, 1, 12, False), (2, 2, 16, False)], ["-mct", "0"], wrap=True)

# Irreversible 9-7, ICT, quantisation styles.
for name, comps, args in (
    ("irr-gray8", G8, ["-I"]),
    ("irr-rgb8", RGB8, ["-I"]),
    ("irr-rgb8-r8", RGB8, ["-I", "-r", "8"]),
    ("irr-rgb8-r30", RGB8, ["-I", "-r", "30"]),
    ("irr-rgb8-nomct", RGB8, ["-I", "-mct", "0", "-r", "12"]),
    ("irr-rgb8-layers", RGB8, ["-I", "-r", "30,12,5"]),
    ("irr-rgb8-tiles", RGB8, ["-I", "-t", "32,32", "-r", "10"]),
    ("irr-rgb8-progs", RGB8, ["-I", "-p", "RPCL", "-c", "[32,32],[16,16]", "-r", "10"]),
    ("irr-gray8-nres2", G8, ["-I", "-n", "2", "-r", "6"]),
    ("irr-gray8-styles", G8, ["-I", "-M", "63", "-r", "6"]),
    ("irr-rgba", RGB8 + G8, ["-I", "-r", "10"]),
):
    case(name, W, H, comps, args, tol=1, reduces=(1, 2) if name in ("irr-rgb8", "irr-gray8", "irr-rgb8-r8") else ())
case("irr-gray12", W, H, [(1, 1, 12, False)], ["-I", "-r", "6"], tol=16)  # 1 LSB at 8 bits is 16 at 12 bits
case("irr-gray16", W, H, [(1, 1, 16, False)], ["-I", "-r", "6"], tol=256)
case("irr-gray8s", W, H, [(1, 1, 8, True)], ["-I", "-r", "5"], tol=1)
case("irr-sub420", W, H, [(1, 1, 8, False), (2, 2, 8, False), (2, 2, 8, False), (1, 1, 8, False)], ["-I", "-mct", "0", "-r", "8"], tol=1, wrap=True)
case("irr-region", 150, 110, RGB8, ["-I", "-r", "8", "-t", "64,64"], tol=1, regions=((30, 20, 100, 90),))

# Hand-wrapped JP2 files: palette, colour specification, channel definitions.


def wrap_case(name, w, h, comps, args, build, tol=0, reduces=(), exp_raw=False):
    with tempfile.TemporaryDirectory() as tmp:
        raw = os.path.join(tmp, "in.raw")
        fa = write_raw(raw, w, h, comps)
        cs = os.path.join(tmp, "cs.j2k")
        r = run([os.path.join(OPJ, "opj_compress"), "-i", raw, "-o", cs, "-F", fa] + args)
        if r.returncode != 0:
            print("SKIP", name, (r.stdout + r.stderr)[:100])
            return
        with open(cs, "rb") as f:
            data = f.read()
        path = os.path.join(OUT, name + ".jp2")
        with open(path, "wb") as f:
            f.write(build(data))
        ok, msg = expectation(cs if exp_raw else path, name + ".exp", tmp=tmp)
        if not ok:
            print("NOEXP", name, msg[-300:])
            os.remove(path)
            return
        manifest.append((name, name + ".jp2", "image", 0, "", tol, name + ".exp"))
        for rd in reduces:
            ok, msg = expectation(path, "%s-r%d.exp" % (name, rd), ["-r", str(rd)], tmp)
            if ok:
                manifest.append(("%s-r%d" % (name, rd), name + ".jp2", "image", rd, "", tol, "%s-r%d.exp" % (name, rd)))


def palette(entries, depths=(8, 8, 8)):
    pc = struct.pack(">HB", len(entries), len(depths)) + bytes(d - 1 for d in depths)
    for e in entries:
        for v in e:
            pc += bytes([v])
    return box(b"pclr", pc)


pal256 = [((i * 5) & 255, (i * 3 + 40) & 255, 255 - i) for i in range(256)]
pal16 = [((i * 17) & 255, (255 - i * 9) & 255, (i * 40) & 255) for i in range(16)]
cmap3 = box(b"cmap", b"".join(struct.pack(">HBB", 0, 1, c) for c in range(3)))

wrap_case("jp2-palette8", W, H, G8, [],
          lambda d: jp2(d, W, H, 1, 7, colr_enum(16), palette(pal256) + cmap3))
wrap_case("jp2-palette4", W, H, [(1, 1, 4, False)], [],
          lambda d: jp2(d, W, H, 1, 3, colr_enum(16), palette(pal16) + cmap3), reduces=(1,))

wrap_case("jp2-gray", W, H, G8, [], lambda d: jp2(d, W, H, 1, 7, colr_enum(17)))
wrap_case("jp2-srgb", W, H, RGB8, [], lambda d: jp2(d, W, H, 3, 7, colr_enum(16)), reduces=(1,))
wrap_case("jp2-rgba-cdef", W, H, RGB8 + G8, [],
          lambda d: jp2(d, W, H, 4, 7, colr_enum(16),
                        box(b"cdef", struct.pack(">H", 4) + b"".join(
                            struct.pack(">HHH", i, 0 if i < 3 else 1, i + 1 if i < 3 else 0) for i in range(4)))))
wrap_case("jp2-cdef-reordered", W, H, RGB8, ["-mct", "0"],
          lambda d: jp2(d, W, H, 3, 7, colr_enum(16),
                        box(b"cdef", struct.pack(">H", 3) + b"".join(
                            struct.pack(">HHH", i, 0, (2, 3, 1)[i]) for i in range(3)))))
wrap_case("jp2-sycc444", W, H, RGB8, ["-mct", "0"], lambda d: jp2(d, W, H, 3, 7, colr_enum(18)), tol=1)
wrap_case("jp2-sycc420", W, H, [(1, 1, 8, False), (2, 2, 8, False), (2, 2, 8, False)], ["-mct", "0"],
          lambda d: jp2(d, W, H, 3, 7, colr_enum(18)), tol=1)
wrap_case("jp2-cmyk", W, H, [(1, 1, 8, False)] * 4, ["-mct", "0"], lambda d: jp2(d, W, H, 4, 7, colr_enum(12)), exp_raw=True)

# ICC: a minimal valid-looking profile header is enough for the box walk; the
# decoder must hand the bytes back untouched.
icc = bytearray(128 + 4 + 12)
icc[0:4] = struct.pack(">I", len(icc))
icc[12:16] = b"mntr"
icc[16:20] = b"RGB "
icc[20:24] = b"XYZ "
icc[36:40] = b"acsp"
open(os.path.join(OUT, "icc.bin"), "wb").write(bytes(icc))
wrap_case("jp2-icc", W, H, RGB8, [],
          lambda d: jp2(d, W, H, 3, 7, box(b"colr", struct.pack(">BBB", 2, 0, 0) + bytes(icc))))

with open(os.path.join(OUT, "manifest.tsv"), "w") as f:
    for row in manifest:
        f.write("\t".join(str(x) for x in row) + "\n")
print("cases:", len(manifest))
