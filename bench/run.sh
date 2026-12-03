#!/bin/bash
# Usage: bench/run.sh <benchmark regexp> <count> <benchtime> [out file]
# Runs the paired rows (impl=... sub-benchmarks) in this module. Compare the
# columns with: benchstat -col /impl out.txt
set -e
cd "$(dirname "$0")"
export GOTOOLCHAIN=${GOTOOLCHAIN:-local}
# The library requires onefont and onepdf, which are not published yet, so the
# run needs a workspace that holds them: GOWORK names one, or ONEFONT_GO and
# ONEPDF_GO (checkouts of the two modules) let this script write one.
if [ -z "${GOWORK:-}" ]; then
  : "${ONEFONT_GO:?set GOWORK, or ONEFONT_GO and ONEPDF_GO}" "${ONEPDF_GO:?set GOWORK, or ONEFONT_GO and ONEPDF_GO}"
  root=$(cd .. && pwd)
  mkdir -p "$root/.cache"
  printf 'go 1.24\n\nuse (\n\t%s\n\t%s\n\t%s\n\t%s\n\t%s\n)\n' "$root" "$root/bench" "$ONEFONT_GO" "$ONEPDF_GO" "$ONEPDF_GO/fonts" > "$root/.cache/go.work"
  export GOWORK=$root/.cache/go.work
fi
[ -z "${ONEPDF_GO:-}" ] || ./seedmod.sh
echo "# $(date -u +%FT%TZ) $(go version) cpu: $(grep -m1 'model name' /proc/cpuinfo | cut -d: -f2) cores: $(nproc) load: $(cut -d' ' -f1-3 /proc/loadavg)"
GOMAXPROCS=${GOMAXPROCS:-8} go test -run '^$' -bench "$1" -benchtime "${3:-1s}" -count "${2:-1}" -timeout 3000s ${4:+-cpuprofile ${4}.prof} . | tee ${4:-/dev/null}
echo "# load after: $(cut -d' ' -f1-3 /proc/loadavg)"
