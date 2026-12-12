#!/usr/bin/env python3
"""Extract the JBIG2 streams of our conformance suite's PDF cases and the
expected bits, with two independent decoders (poppler's pdfimages and
Ghostscript).

usage: extract_reference.py CASES_DIR OUT_DIR

For each case directory whose name starts with "jbig2-" it writes
NAME.jb2e (the image stream), NAME.jb2g (the globals, if any), NAME.size
("W H") and the decoded bits as NAME.poppler.pbm and NAME.gs.pbm.
"""
import os, re, shutil, subprocess, sys, tempfile


def objects(pdf):
    out = {}
    for m in re.finditer(rb"(\d+) 0 obj\s*(<<.*?>>)\s*stream\r?\n", pdf, re.S):
        num, d = int(m.group(1)), m.group(2)
        ln = int(re.search(rb"/Length (\d+)", d).group(1))
        out[num] = (d, pdf[m.end():m.end() + ln])
    return out


def read_pbm(path):
    b = open(path, "rb").read()
    m = re.match(rb"P4\s+(?:#[^\n]*\n\s*)*(\d+)\s+(\d+)\s", b)
    if not m:
        return None
    return int(m.group(1)), int(m.group(2)), b[m.end():]


def crop_pbm(src, dst, x0, y0, w, h):
    img = read_pbm(src)
    if img is None:  # Ghostscript refused the file (a deliberately damaged case)
        return
    pw, ph, data = img
    stride = (pw + 7) // 8
    rows = []
    for y in range(y0, y0 + h):
        row = bytearray((w + 7) // 8)
        for x in range(w):
            sx = x0 + x
            if 0 <= y < ph and 0 <= sx < pw and data[y * stride + sx // 8] >> (7 - sx % 8) & 1:
                row[x // 8] |= 0x80 >> (x % 8)
        rows.append(bytes(row))
    open(dst, "wb").write(b"P4\n%d %d\n" % (w, h) + b"".join(rows))


def crop_ref_png(src, dst, x0, y0, w, h):
    """The conformance suite's expected raster of the page (needs Pillow): dark pixels are 1."""
    try:
        from PIL import Image
    except ImportError:
        return
    im = Image.open(src).convert("L")
    rows = []
    for y in range(y0, y0 + h):
        row = bytearray((w + 7) // 8)
        for x in range(w):
            if im.getpixel((x0 + x, y)) < 128:
                row[x // 8] |= 0x80 >> (x % 8)
        rows.append(bytes(row))
    open(dst, "wb").write(b"P4\n%d %d\n" % (w, h) + b"".join(rows))


def main():
    src, dst = sys.argv[1:3]
    os.makedirs(dst, exist_ok=True)
    for name in sorted(os.listdir(src)):
        if not name.startswith("jbig2-"):
            continue
        pdf = open(os.path.join(src, name, "input.pdf"), "rb").read()
        objs = objects(pdf)
        img = [(d, s) for d, s in objs.values() if b"/JBIG2Decode" in d]
        if not img:
            continue
        d, data = img[0]
        w = int(re.search(rb"/Width (\d+)", d).group(1))
        h = int(re.search(rb"/Height (\d+)", d).group(1))
        open(f"{dst}/{name}.jb2e", "wb").write(data)
        open(f"{dst}/{name}.size", "w").write(f"{w} {h}\n")
        if re.search(rb"/Decode\s*\[\s*1\s+0\s*\]", d) or re.search(rb"/ImageMask\s+true", d):
            # The PDF consumer inverts these; the decoders' output is raw bits.
            open(f"{dst}/{name}.invert", "w").write("1\n")
        g = re.search(rb"/JBIG2Globals (\d+) 0 R", d)
        if g:
            open(f"{dst}/{name}.jb2g", "wb").write(objs[int(g.group(1))][1])
        with tempfile.TemporaryDirectory() as t:
            subprocess.run(["pdfimages", os.path.join(src, name, "input.pdf"), t + "/p"], check=False,
                           stderr=subprocess.DEVNULL)
            fs = sorted(os.listdir(t))
            if fs:
                shutil.move(os.path.join(t, fs[0]), f"{dst}/{name}.poppler.pbm")
            # Ghostscript draws the page at 72 dpi; the image sits at a known
            # offset, so crop it back out.
            box = re.search(rb"/MediaBox \[0 0 (\d+) (\d+)\]", pdf)
            cm = re.search(rb"(\d+) 0 0 (\d+) (\d+) (\d+) cm", pdf)
            if box and cm:
                ph = int(box.group(2))
                x0, y0 = int(cm.group(3)), int(cm.group(4))
                # Ghostscript's sandbox profile only allows stdin, stdout and its own
                # temporary files, so it runs without TMPDIR.
                with open(os.path.join(src, name, "input.pdf"), "rb") as fin, open(t + "/g.pbm", "wb") as fout:
                    subprocess.run(["gs", "-q", "-dNOPAUSE", "-dBATCH", "-dNOSAFER", "-sDEVICE=pbmraw", "-r72",
                                    "-dGraphicsAlphaBits=1", "-dTextAlphaBits=1", "-sOutputFile=-", "-"],
                                   stdin=fin, stdout=fout, stderr=subprocess.DEVNULL, check=False,
                                   env={k: v for k, v in os.environ.items() if k != "TMPDIR"})
                ref_png = os.path.join(src, name, "expected-0.png")
                if os.path.exists(ref_png):
                    crop_ref_png(ref_png, f"{dst}/{name}.suite.pbm", x0, ph - y0 - h, w, h)
                if os.path.getsize(t + "/g.pbm") > 0:
                    crop_pbm(t + "/g.pbm", f"{dst}/{name}.gs.pbm", x0, ph - y0 - h, w, h)


if __name__ == "__main__":
    main()
