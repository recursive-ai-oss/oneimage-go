#!/usr/bin/env python3
"""Floor table: oneimage against the published C# package at the same degree.

Usage: table.py floors.txt

floors.txt is the output of `gate.sh floors`: Go benchmark lines whose name
ends in -<GOMAXPROCS>, and C# lines `row<TAB>time ms<TAB>detail` under
`# C# degree <n>` headers. For each row and degree the table shows the median
of the repetitions of both sides and the ratio; a Go time at or under the C#
time is "under", otherwise "over".
"""
import re
import statistics
import sys
from collections import OrderedDict

ROWS = [  # (prefix of the Go benchmark name, C# row name)
    ("WebPEncodeLossy/case=400x300", "webp-lossy-400x300"),
    ("WebPEncodeLossy/case=2000x1500", "webp-lossy-2000x1500"),
    ("ICCCMYK", "icc-cmyk"),
    ("MetafileRender", "metafile"),
    ("LayerFlatten10", "layers10"),
]


def main(path):
    go = {}  # (csharp row, degree) -> [ms]
    cs = {}
    degree = None
    for line in open(path):
        m = re.match(r"# C# degree (\d+)", line)
        if m:
            degree = int(m.group(1))
            continue
        m = re.match(r"Benchmark(\S+?)-(\d+)\s+\d+\s+([\d.]+) ns/op", line)
        if m:
            for prefix, row in ROWS:
                if m.group(1).startswith(prefix):
                    go.setdefault((row, int(m.group(2))), []).append(float(m.group(3)) / 1e6)
            continue
        m = re.match(r"(\S+)\t([\d.]+) ms", line)
        if m and degree:
            cs.setdefault((m.group(1), degree), []).append(float(m.group(2)))
    print("| Row | GOMAXPROCS / C# degree | oneimage | C# floor | ratio | verdict |")
    print("|---|---:|---:|---:|---:|---|")
    for _, row in ROWS:
        for deg in (4, 8, 16):
            g, c = go.get((row, deg)), cs.get((row, deg))
            if not g or not c:
                continue
            gm, cm = statistics.median(g), statistics.median(c)
            r = gm / cm
            print("| %s | %d | %.2f ms | %.2f ms | %.2f | %s |" % (row, deg, gm, cm, r, "under" if r <= 1 else "over"))


if __name__ == "__main__":
    main(sys.argv[1])
