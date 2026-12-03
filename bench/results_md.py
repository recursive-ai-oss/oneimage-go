#!/usr/bin/env python3
"""Builds RESULTS.md from the raw benchmark outputs in results/.

Usage: results_md.py [-main f ...] [-floors f ...] [-single f ...] > RESULTS.md

-main files are `gate.sh main` outputs (paired rows, GOMAXPROCS 8); -floors
files are `gate.sh floors` outputs (Go rows named ...-<GOMAXPROCS>, C# rows
under `# C# degree <n>` headers). Files are read in order and a later file
replaces the rows it measures again (a paired row by name, a floor row by name
and degree), so a partial re-run can be added after the full run. Verdicts:
ratio (oneimage / comparison, medians) under 0.95 is ahead, 0.95 to 1.05 a tie,
over 1.05 behind. Floor rows are judged at degrees 4 and 8; 16 is shown for
information.
"""
import re
import statistics
import sys
from collections import OrderedDict

FLOORS = [  # (Go benchmark name prefix, C# row name, label)
    ("WebPEncodeLossy/case=400x300", "webp-lossy-400x300", "lossy WebP encode 400x300"),
    ("WebPEncodeLossy/case=2000x1500", "webp-lossy-2000x1500", "lossy WebP encode 2000x1500"),
    ("ICCCMYK", "icc-cmyk", "CMYK to sRGB through a LUT profile"),
    ("MetafileRender", "metafile", "metafile render"),
    ("LayerFlatten10", "layers10", "flatten ten 24 MP layers"),
    ("PDFRender/page=vector/impl=oneimage", "pdf-vector", "PDF vector page at 150 dpi"),
    ("PDFRender/page=text/impl=oneimage", "pdf-text", "PDF text page at 150 dpi"),
    ("PDFRender/page=image/impl=oneimage", "pdf-image", "PDF image page at 150 dpi"),
]
# Rows that have a pure-Go competitor are judged against it; their C# figures
# are shown for information.
INFO_FLOORS = {"pdf-vector", "pdf-text", "pdf-image"}
BAR_DEGREES = (4, 8)
INFO_IMPL = {"xfont"}


def verdict(r):
    return "ahead" if r < 0.95 else ("tie" if r <= 1.05 else "BEHIND")


def mem(b):
    return "%.2f MiB" % (b / 1048576) if b >= 1048576 else "%.1f KiB" % (b / 1024)


def read_main(files):
    rows = OrderedDict()  # row -> impl -> [(ms, B, allocs)]
    notes, again = [], []
    for f in files:
        seen = {}
        for line in open(f):
            if line.startswith("#"):
                notes.append((f, line.strip()))
                continue
            m = re.match(r"Benchmark(\S+?)(?:-\d+)?\s+\d+\s+([\d.]+) ns/op(?:.*?(\d+) B/op\s+(\d+) allocs/op)?", line)
            if not m:
                continue
            name = m.group(1)
            mm = re.search(r"(?:^|/)impl=([^/]+)(/|$)", name)
            if mm:
                row = (name[: mm.start()] + name[mm.end() - (1 if mm.group(2) else 0):]).strip("/")
                impl = mm.group(1)
            else:
                row, impl = name, "oneimage"
            seen.setdefault(row, {}).setdefault(impl, []).append((float(m.group(2)) / 1e6, int(m.group(3) or 0), int(m.group(4) or 0)))
        for row, d in seen.items():
            if row in rows:
                again.append(row)
            rows[row] = d  # a later file replaces the whole row
    return rows, notes, again


def read_floors(files):
    go, cs, notes, again = {}, {}, [], []
    for f in files:
        sgo, scs = {}, {}
        deg = None
        for line in open(f):
            if line.startswith("#"):
                notes.append((f, line.strip()))
                m = re.match(r"# C# degree (\d+)", line)
                if m:
                    deg = int(m.group(1))
                continue
            m = re.match(r"Benchmark(\S+?)-(\d+)\s+\d+\s+([\d.]+) ns/op(?:.*?(\d+) B/op\s+(\d+) allocs/op)?", line)
            if m:
                for prefix, row, _ in FLOORS:
                    if m.group(1).startswith(prefix):
                        sgo.setdefault((row, int(m.group(2))), []).append((float(m.group(3)) / 1e6, int(m.group(4) or 0)))
                continue
            m = re.match(r"([a-z0-9-]+)\t([\d.]+) ms", line)
            if m and deg:
                scs.setdefault((m.group(1), deg), []).append(float(m.group(2)))
        again += [k for k in list(sgo) + list(scs) if k in go or k in cs]
        # Figures of one row from different builds must not sit side by side:
        # a degree the later file does not cover is dropped.
        for row in {k[0] for k in list(sgo) + list(scs)}:
            for d in (go, cs):
                for k in [k for k in d if k[0] == row and k not in sgo and k not in scs]:
                    del d[k]
        go.update(sgo)
        cs.update(scs)
    return go, cs, notes, again


def main(argv):
    mains, floors, singles, cur = [], [], [], None
    for a in argv:
        if a == "-main":
            cur = mains
        elif a == "-single":
            cur = singles
        elif a == "-floors":
            cur = floors
        else:
            cur.append(a)
    rows, mnotes, magain = read_main(mains)
    go, cs, fnotes, fagain = read_floors(floors)
    srows, snotes, _ = read_main(singles)

    behind = []
    out = []
    w = out.append

    # Floor table.
    ftab = ["| Row | GOMAXPROCS / C# degree | oneimage | B/op | C# 1.11.2 | ratio | verdict |", "|---|---:|---:|---:|---:|---:|---|"]
    fl8 = {}
    for _, row, label in FLOORS:
        for deg in (4, 8, 16):
            if (row, deg) not in go or (row, deg) not in cs:
                continue
            t = statistics.median(x[0] for x in go[(row, deg)])
            b = statistics.median(x[1] for x in go[(row, deg)])
            c = statistics.median(cs[(row, deg)])
            r = t / c
            if deg in BAR_DEGREES and row not in INFO_FLOORS:
                v = verdict(r)
                if v == "BEHIND":
                    behind.append("%s at degree %d: %.2f ms against C# %.2f ms (ratio %.2f)" % (label, deg, t, c, r))
            else:
                v = "information (%s)" % verdict(r).lower()
            if deg == 8:
                fl8[row] = c
            ftab.append("| %s | %d | %.2f ms | %s | %.2f ms | %.2f | %s |" % (row, deg, t, mem(b), c, r, v))

    # Paired table.
    ptab = ["| Row | oneimage | B/op | allocs/op | compared with | time | ratio | verdict |", "|---|---:|---:|---:|---|---:|---:|---|"]
    cmap = {p: r for p, r, _ in FLOORS}
    for row, d in rows.items():
        mine = "oneimage-parallel" if "oneimage-parallel" in d else "oneimage"
        if mine not in d:
            continue
        t = statistics.median(x[0] for x in d[mine])
        b = statistics.median(x[1] for x in d[mine])
        a = statistics.median(x[2] for x in d[mine])
        comp = {k: statistics.median(x[0] for x in v) for k, v in d.items() if not k.startswith("oneimage")}
        real = {k: v for k, v in comp.items() if k not in INFO_IMPL}
        info = {k: v for k, v in comp.items() if k in INFO_IMPL}
        if real:
            k = min(real, key=real.get)
            r = t / real[k]
            cmpn, ct, rr, v = k, "%.2f ms" % real[k], "%.2f" % r, verdict(r)
            if v == "BEHIND":
                behind.append("%s: %.2f ms against %s %.2f ms (ratio %.2f)" % (row, t, k, real[k], r))
        elif info:
            k = next(iter(info))
            cmpn, ct, rr, v = k + " (no shaping)", "%.2f ms" % info[k], "%.2f" % (t / info[k]), "information"
        elif any(row.startswith(p) for p in cmap) and fl8.get(next(cmap[p] for p in cmap if row.startswith(p))):
            key = next(cmap[p] for p in cmap if row.startswith(p))
            c = fl8[key]
            # Same group as the floor: the Go time measured beside it.
            t = statistics.median(x[0] for x in go[(key, 8)])
            b = statistics.median(x[1] for x in go[(key, 8)])
            r = t / c
            cmpn, ct, rr, v = "C# 1.11.2, degree 8", "%.2f ms" % c, "%.2f" % r, verdict(r)
            if v == "BEHIND":
                behind.append("%s: %.2f ms against C# %.2f ms (ratio %.2f)" % (row, t, c, r))
        else:
            cmpn, ct, rr, v = "none", "-", "-", "absolute figure (no competitor, no floor)"
        ptab.append("| %s | %.2f ms | %s | %d | %s | %s | %s | %s |" % (row, t, mem(b), a, cmpn, ct, rr, v))

    w("# Benchmark results")
    w("")
    w("Speed bar: every row at or ahead of the fastest pure-Go competitor; rows with no pure-Go competitor at or under")
    w("the published C# package (`RecursiveAI.OneImage` 1.11.2) at the same degree of parallelism, judged at degrees 4")
    w("and 8 (degree 16 is shown for information). Ratio is oneimage time over the comparison's, medians: under 0.95")
    w("is **ahead**, 0.95 to 1.05 a **tie** (it passes), over 1.05 **BEHIND**.")
    w("")
    if behind:
        w("**Behind in this run:**")
        for x in behind:
            w("- " + x)
    else:
        w("**Every row is ahead or tied** in this run.")
    w("")
    w("## Machine and method")
    w("")
    w("- AMD Ryzen 9 7950X3D, 16 cores / 32 threads, Linux; Go and .NET versions in the run records below;")
    w("  `RecursiveAI.OneImage` and `.Metafile` 1.11.2 from nuget.org.")
    w("- Competitors (`bench/go.mod`): the standard library; golang.org/x/image v0.24.0; github.com/disintegration/imaging v1.6.2;")
    w("  github.com/HugoSmits86/nativewebp v1.3.0; github.com/fogleman/gg v1.3.0; github.com/go-text/typesetting v0.3.5;")
    w("  github.com/mandykoh/prism v0.35.3; github.com/oov/psd; github.com/srwiley/oksvg.")
    w("  The PDF rows are in their own module, `bench/pdf` (the competitor needs Go 1.26): github.com/richardwilkes/pdfview v0.5.0.")
    w("  pdfview renders a page on one thread, while oneimage uses up to 8 workers per page (queued shapes are painted in")
    w("  parallel bands; the pixels do not depend on the count). The PDF rows are judged at GOMAXPROCS 8 as the other")
    w("  paired rows are; oneimage at GOMAXPROCS=1 is shown beside them as information.")
    w("- Every row first checks that both sides produce the same result (identical pixels for lossless work, a bounded")
    w("  error for lossy) and only then times them; a mismatch aborts the run.")
    w("- Paired rows: `go test -bench -benchtime 300ms -count 5` at GOMAXPROCS 8, median of the five. Floor rows: Go at")
    w("  GOMAXPROCS 4 and 8 (`-count 5`; layer flatten 8 iterations x 3) against C# at degree 4 and 8 (3 runs each)")
    w("  on the same machine in the same window. Timing runs reserve the whole machine.")
    w("- A group starts only once the one-minute load average is 2 or less (the script waits for it); the loads before,")
    w("  during and after each group are in the run records below. Other work of ours is not run during a group.")
    w("- Raw outputs are in `results/`; this file is rebuilt from them by `results_md.py`.")
    w("")
    w("## Floor rows: oneimage against C# at the same degree")
    w("")
    w("\n".join(ftab))
    w("")
    w("## Paired rows (GOMAXPROCS 8)")
    w("")
    w("The comparison is the fastest competitor; rows with no pure-Go competitor use the C# floor at degree 8 from above.")
    w("The deflate rows use the parallel writer the library's encoders use on large data. `xfont` draws text with no")
    w("shaping or bidi and is shown for information. B/op and allocs/op are oneimage's, medians.")
    w("")
    w("\n".join(ptab))
    w("")
    if srows:
        w("## PDF pages on one thread (information)")
        w("")
        w("pdfview renders on one thread; oneimage uses up to 8 workers per page. The same pages with GOMAXPROCS=1, so the")
        w("comparison is honest about where the time goes (medians; the pdfview column is the paired run above).")
        w("")
        w("| Page | oneimage, 1 thread | oneimage, 8 threads | pdfview | ratio, 1 thread |")
        w("|---|---:|---:|---:|---:|")
        for row, d in srows.items():
            if "oneimage" not in d:
                continue
            t1 = statistics.median(x[0] for x in d["oneimage"])
            p = rows.get(row, {})
            t8 = statistics.median(x[0] for x in p["oneimage"]) if "oneimage" in p else None
            pv = statistics.median(x[0] for x in p["pdfview"]) if "pdfview" in p else None
            w("| %s | %.2f ms | %s | %s | %s |" % (row, t1, "%.2f ms" % t8 if t8 else "-", "%.2f ms" % pv if pv else "-", "%.2f" % (t1 / pv) if pv else "-"))
        w("")
    w("## Run records")
    w("")
    for title, notes in (("paired", mnotes), ("floors", fnotes), ("one thread", snotes)):
        cur = None
        for f, line in notes:
            if f != cur:
                cur = f
                w("")
                w("`%s` (%s group):" % (f.split("/")[-1], title))
                w("")
            w("    " + line)
    if magain or fagain:
        w("Measured again in a later run (the later figures are the ones above): paired rows " + (", ".join(sorted(set(magain))) or "none") +
          "; floor rows " + (", ".join("%s at degree %d" % k for k in sorted(set(fagain))) or "none") + ".")
        w("All other rows are from the first full run, which was made before those changes.")
        w("")
    print("\n".join(out))


if __name__ == "__main__":
    main(sys.argv[1:])
