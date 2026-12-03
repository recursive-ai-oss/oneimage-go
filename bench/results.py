#!/usr/bin/env python3
"""Turns `go test -bench` output into the results table.

Usage: results.py [-floors floors.json] out1.txt [out2.txt ...]

Every sub-benchmark name carries `impl=<name>`. Rows are the names with the
impl part removed. For each row the table shows the median ns/op over all
repetitions of oneimage and of the fastest competitor, their ratio and the
verdict. Implementations whose name starts with `oneimage` are ours, and
`xfont` rows are informational (a font drawer with no shaping, no bar). A row
with no competitor is judged against the floor given in floors.json: a map
from row name to milliseconds.
"""
import json
import re
import statistics
import sys
from collections import OrderedDict

INFO = {"xfont"}  # no like-for-like competitor: shown, not judged


def main(argv):
    floors = {}
    files = []
    it = iter(argv)
    for a in it:
        if a == "-floors":
            floors = json.load(open(next(it)))
        else:
            files.append(a)
    rows = OrderedDict()
    for f in files:
        for line in open(f):
            m = re.match(r"Benchmark(\S+?)(?:-\d+)?\s+\d+\s+([\d.]+) ns/op", line)
            if not m:
                continue
            name, ns = m.group(1), float(m.group(2))
            mm = re.search(r"(?:^|/)impl=([^/]+)(/|$)", name)
            if mm:
                key = (name[: mm.start()] + name[mm.end() - (1 if mm.group(2) else 0):]).strip("/")
                impl = mm.group(1)
            else:
                key, impl = name, "oneimage"
            rows.setdefault(key, {}).setdefault(impl, []).append(ns)
    print("| Row | oneimage | fastest competitor | ratio | verdict |")
    print("|---|---:|---|---:|---|")
    for key, d in rows.items():
        # The parallel deflate writer is the one library encoders use on large
        # data; the sequential one is shown on its own row.
        mine = "oneimage-parallel" if "oneimage-parallel" in d else "oneimage"
        if mine not in d:
            continue
        one = statistics.median(d[mine])
        comp = {k: statistics.median(v) for k, v in d.items() if not k.startswith("oneimage")}
        real = {k: v for k, v in comp.items() if k not in INFO}
        if real:
            best = min(real, key=real.get)
            r = one / real[best]
            verdict = "ahead" if r < 0.95 else ("tie" if r <= 1.05 else "behind")
            print("| %s | %.2f ms | %s %.2f ms | %.2f | %s |" % (key, one / 1e6, best, real[best] / 1e6, r, verdict))
        elif comp:
            best = min(comp, key=comp.get)
            print("| %s | %.2f ms | %s %.2f ms (no shaping) | %.2f | informational |" % (key, one / 1e6, best, comp[best] / 1e6, one / comp[best]))
        elif key in floors:
            fl = floors[key]
            r = one / 1e6 / fl
            print("| %s | %.2f ms | floor %.2f ms | %.2f | %s |" % (key, one / 1e6, fl, r, "under" if r <= 1 else "over"))
        else:
            print("| %s | %.2f ms | - | - | no competitor |" % (key, one / 1e6))


if __name__ == "__main__":
    main(sys.argv[1:])
