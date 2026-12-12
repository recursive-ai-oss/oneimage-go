#!/usr/bin/env python3
"""Turn each page of a standalone JBIG2 file into a one-image PDF and decode
it with two independent decoders.

usage: wrap_file.py FILE.jb2|FILE.jb2e OUT_DIR

Writes, for page N, FILE-pN.jb2e (the page's segments in the embedded
organisation, preceded by nothing: global segments go to FILE-pN.jb2g),
FILE-pN.size, and the decoded bits FILE-pN.poppler.pbm (pdfimages) and
FILE-pN.gs.pbm (Ghostscript).
"""
import os, re, shutil, struct, subprocess, sys, tempfile
sys.path.insert(0, os.path.dirname(__file__))
from extract_reference import read_pbm


def parse_segments(b, header=True):
    if header:
        flags = b[8]
        pos = 9 if flags & 2 else 13
        sequential = flags & 1
    else:
        pos, sequential = 0, 1
    segs = []
    while pos < len(b):
        start = pos
        num, f = struct.unpack(">IB", b[pos:pos + 5])
        pos += 5
        typ = f & 63
        cnt = b[pos] >> 5
        if cnt == 7:
            cnt = struct.unpack(">I", b[pos:pos + 4])[0] & 0x1FFFFFFF
            pos += 4 + (cnt + 8) // 8
        else:
            pos += 1
        sz = 1 if num <= 256 else 2 if num <= 65536 else 4
        pos += cnt * sz
        if f & 0x40:
            page = struct.unpack(">I", b[pos:pos + 4])[0]
            pos += 4
        else:
            page = b[pos]
            pos += 1
        length = struct.unpack(">I", b[pos:pos + 4])[0]
        pos += 4
        segs.append([typ, page, b[start:pos], length])
        if not sequential:
            if typ == 51:
                break
            continue
        segs[-1].append(b[pos:pos + length])
        pos += length
    if not sequential:
        for s in segs:
            s.append(b[pos:pos + s[3]])
            pos += s[3]
    return segs


def pdf(w, h, stream, globals_):
    objs = []
    def add(body):
        objs.append(body)
        return len(objs)
    gref = ""
    if globals_:
        g = add(b"<< /Length %d >>\nstream\n" % len(globals_) + globals_ + b"\nendstream")
        gref = " /DecodeParms << /JBIG2Globals %d 0 R >>" % g
    im = add(b"<< /Type /XObject /Subtype /Image /Width %d /Height %d /ColorSpace /DeviceGray /BitsPerComponent 1 "
             b"/Filter /JBIG2Decode%s /Length %d >>\nstream\n" % (w, h, gref.encode(), len(stream)) + stream + b"\nendstream")
    content = b"q %d 0 0 %d 0 0 cm /Im Do Q" % (w, h)
    c = add(b"<< /Length %d >>\nstream\n" % len(content) + content + b"\nendstream")
    pages = len(objs) + 2
    pg = add(b"<< /Type /Page /Parent %d 0 R /MediaBox [0 0 %d %d] /Contents %d 0 R /Resources << /XObject << /Im %d 0 R >> >> >>"
             % (pages, w, h, c, im))
    add(b"<< /Type /Pages /Kids [%d 0 R] /Count 1 >>" % pg)
    add(b"<< /Type /Catalog /Pages %d 0 R >>" % pages)
    out = b"%PDF-1.7\n"
    offs = []
    for i, o in enumerate(objs):
        offs.append(len(out))
        out += b"%d 0 obj\n" % (i + 1) + o + b"\nendobj\n"
    x = len(out)
    out += b"xref\n0 %d\n0000000000 65535 f \n" % (len(objs) + 1)
    for o in offs:
        out += b"%010d 00000 n \n" % o
    out += b"trailer\n<< /Size %d /Root %d 0 R >>\nstartxref\n%d\n%%%%EOF\n" % (len(objs) + 1, len(objs), x)
    return out


def main():
    src, dst = sys.argv[1:3]
    os.makedirs(dst, exist_ok=True)
    b = open(src, "rb").read()
    base = os.path.splitext(os.path.basename(src))[0]
    if b[:8] == b"\x97JB2\r\n\x1a\n":
        segs = parse_segments(b)
    else:
        # An embedded stream (.jb2e) with an optional globals file (.jb2g).
        segs = parse_segments(b, header=False)
        gf = os.path.splitext(src)[0] + ".jb2g"
        if os.path.exists(gf):
            for s in parse_segments(open(gf, "rb").read(), header=False):
                s[1] = 0
                segs.insert(0, s)
        for s in segs:
            if s[1] != 0:
                s[1] = 1
    pages = sorted({s[1] for s in segs if s[1] not in (0,)})
    for p in pages:
        glob = b"".join(s[2] + s[4] for s in segs if s[1] == 0)
        mine = b"".join(s[2] + s[4] for s in segs if s[1] == p)
        info = [s for s in segs if s[1] == p and s[0] == 48][0]
        w, h = struct.unpack(">II", info[4][:8])
        name = f"{base}-p{p}"
        open(f"{dst}/{name}.jb2e", "wb").write(mine)
        if glob:
            open(f"{dst}/{name}.jb2g", "wb").write(glob)
        open(f"{dst}/{name}.size", "w").write(f"{w} {h}\n")
        doc = pdf(w, h, mine, glob)
        with tempfile.TemporaryDirectory() as t:
            open(t + "/in.pdf", "wb").write(doc)
            subprocess.run(["pdfimages", t + "/in.pdf", t + "/p"], stderr=subprocess.DEVNULL)
            fs = sorted(f for f in os.listdir(t) if f.startswith("p-"))
            if fs:
                shutil.move(os.path.join(t, fs[0]), f"{dst}/{name}.poppler.pbm")
            with open(t + "/in.pdf", "rb") as fin, open(t + "/g.pbm", "wb") as fout:
                subprocess.run(["gs", "-q", "-dNOPAUSE", "-dBATCH", "-dNOSAFER", "-sDEVICE=pbmraw", "-r72",
                                "-dGraphicsAlphaBits=1", "-sOutputFile=-", "-"], stdin=fin, stdout=fout,
                               stderr=subprocess.DEVNULL, env={k: v for k, v in os.environ.items() if k != "TMPDIR"})
            img = read_pbm(t + "/g.pbm")
            if img and img[0] == w and img[1] == h:
                shutil.copy(t + "/g.pbm", f"{dst}/{name}.gs.pbm")


if __name__ == "__main__":
    main()
