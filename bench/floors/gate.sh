#!/bin/bash
# One publishable group on a quiet machine: records the CPU, core count and load
# before, during and after, and runs the rows with several repetitions.
# Usage (from the repository root, with nodeenv.sh sourced):
#   bench/floors/gate.sh main out.txt        # every paired row (BENCH=regexp narrows it)
#   bench/floors/gate.sh floors out.txt      # floor rows, Go side and C# side, at degrees 4, 8, 16
#   bench/floors/gate.sh pdf out.txt         # the PDF page rows against the pure-Go renderer (own module)
# The floors group can be narrowed to re-measure some rows: DEGREES="4 8",
# GO_ROWS=ICCCMYK (a -bench regexp), CS_ROWS=icc-cmyk (C# row names, space separated),
# LAYERS=0 to skip the layer flatten rows, PDF=0 to skip the PDF page rows.
set -e
group=$1
out=$2
# A group starts once the one-minute load average is 2 or less (at most
# WAIT_LOAD seconds, default 300), so a group does not time the tail of the
# one before it.
for _ in $(seq 1 $(( ${WAIT_LOAD:-300} / 5 ))); do
  awk '{exit !($1 <= 2)}' /proc/loadavg && break
  sleep 5
done
cpu=$(grep -m1 'model name' /proc/cpuinfo | cut -d: -f2)
{
  echo "# $(date -u +%FT%TZ) $(go version) cpu:$cpu threads: $(nproc)"
  echo "# load before: $(cut -d' ' -f1-3 /proc/loadavg)"
} | tee "$out"
case "$group" in
main)
  (cd bench && GOMAXPROCS=${GOMAXPROCS:-8} go test -run '^$' -bench "${BENCH:-.}" -benchtime 300ms -count 5 -timeout 3000s .) | tee -a "$out"
  ;;
pdf)
  bash bench/pdf/run.sh bench "${BENCH:-PDFRender}" 5 300ms | tee -a "$out"
  ;;
floors)
  for p in ${DEGREES:-4 8 16}; do
    echo "# GOMAXPROCS=$p load: $(cut -d' ' -f1-3 /proc/loadavg)" | tee -a "$out"
    (cd bench && GOMAXPROCS=$p go test -run '^$' -bench "${GO_ROWS:-WebPEncodeLossy|ICCCMYK|MetafileRender}" -benchtime 300ms -count 5 .) | sed "s/^\(Benchmark[^ ]*\)-[0-9]* /\1-$p /" | tee -a "$out"
    [ "${PDF:-1}" = 0 ] || bash bench/pdf/run.sh bench 'PDFRender/page=[a-z]+/impl=oneimage$' 5 300ms | sed "s/^\(Benchmark[^ ]*\)-[0-9]* /\1-$p /" | tee -a "$out"
    [ "${LAYERS:-1}" = 0 ] || GOMAXPROCS=$p go test -run '^$' -bench LayerFlatten10 -benchtime 8x -count 3 ./layers | sed "s/^\(Benchmark[^ ]*\)-[0-9]* /\1-$p /" | tee -a "$out"
  done
  for p in ${DEGREES:-4 8 16}; do
    echo "# C# degree $p load: $(cut -d' ' -f1-3 /proc/loadavg)" | tee -a "$out"
    for rep in 1 2 3; do bash bench/floors/run.sh $p $CS_ROWS 2>&1 | grep -v '^Pack\|^Writing' | tee -a "$out"; done
  done
  ;;
esac
echo "# load after: $(cut -d' ' -f1-3 /proc/loadavg)" | tee -a "$out"
