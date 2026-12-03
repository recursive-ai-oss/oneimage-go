#!/bin/bash
# One publishable group on a quiet machine: records the CPU, core count and load
# before, during and after, and runs the rows with several repetitions.
# Usage (from the repository root, with nodeenv.sh sourced):
#   bench/floors/gate.sh main out.txt        # every paired row (BENCH=regexp narrows it)
#   bench/floors/gate.sh floors out.txt      # floor rows, Go side and C# side, at degrees 4, 8, 16
set -e
group=$1
out=$2
cpu=$(grep -m1 'model name' /proc/cpuinfo | cut -d: -f2)
{
  echo "# $(date -u +%FT%TZ) $(go version) cpu:$cpu threads: $(nproc)"
  echo "# load before: $(cut -d' ' -f1-3 /proc/loadavg)"
} | tee "$out"
case "$group" in
main)
  (cd bench && GOMAXPROCS=${GOMAXPROCS:-8} go test -run '^$' -bench "${BENCH:-.}" -benchtime 300ms -count 5 -timeout 3000s .) | tee -a "$out"
  ;;
floors)
  for p in 4 8 16; do
    echo "# GOMAXPROCS=$p load: $(cut -d' ' -f1-3 /proc/loadavg)" | tee -a "$out"
    (cd bench && GOMAXPROCS=$p go test -run '^$' -bench 'WebPEncodeLossy|ICCCMYK|MetafileRender' -benchtime 300ms -count 5 .) | sed "s/^\(Benchmark[^ ]*\)-[0-9]* /\1-$p /" | tee -a "$out"
    GOMAXPROCS=$p go test -run '^$' -bench LayerFlatten10 -benchtime 8x -count 3 ./layers | sed "s/^\(Benchmark[^ ]*\)-[0-9]* /\1-$p /" | tee -a "$out"
  done
  for p in 4 8 16; do
    echo "# C# degree $p load: $(cut -d' ' -f1-3 /proc/loadavg)" | tee -a "$out"
    for rep in 1 2 3; do bash bench/floors/run.sh $p 2>&1 | grep -v '^Pack\|^Writing' | tee -a "$out"; done
  done
  ;;
esac
echo "# load after: $(cut -d' ' -f1-3 /proc/loadavg)" | tee -a "$out"
