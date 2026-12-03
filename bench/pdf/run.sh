#!/bin/bash
# PDF rendering rows. They live in their own module because the pure-Go
# competitor needs a newer Go than the library does.
# Usage: bench/pdf/run.sh bench <regexp> <count> <benchtime> [out file]
#        bench/pdf/run.sh corpus <dir>
# ONEFONT_GO and ONEPDF_GO (checkouts of the two modules the library requires)
# let this script write the workspace; PDF_GOWORK names one instead. GOWORK is
# not used: the other rows' workspace has a lower Go version and does not hold
# this module.
set -e
here=$(cd "$(dirname "$0")" && pwd)
root=$(cd "$here/../.." && pwd)
export GOTOOLCHAIN=${GOTOOLCHAIN:-local} GOPRIVATE=recursiveai.org
if [ -n "${PDF_GOWORK:-}" ]; then
  export GOWORK=$PDF_GOWORK
else
  : "${ONEFONT_GO:?set PDF_GOWORK, or ONEFONT_GO and ONEPDF_GO}" "${ONEPDF_GO:?set PDF_GOWORK, or ONEFONT_GO and ONEPDF_GO}"
  mkdir -p "$root/.cache"
  printf 'go 1.26.0\n\nuse (\n\t%s\n\t%s\n\t%s\n\t%s\n\t%s\n)\n' "$root" "$here" "$ONEFONT_GO" "$ONEPDF_GO" "$ONEPDF_GO/fonts" > "$root/.cache/go-pdf.work"
  export GOWORK=$root/.cache/go-pdf.work
fi
if [ -n "${ONEPDF_GO:-}" ]; then "$root/bench/seedmod.sh"; fi
cd "$here"
case "$1" in
bench)
  shift
  echo "# $(date -u +%FT%TZ) $(go version) cpu: $(grep -m1 'model name' /proc/cpuinfo | cut -d: -f2) cores: $(nproc) load: $(cut -d' ' -f1-3 /proc/loadavg)"
  GOMAXPROCS=${GOMAXPROCS:-8} go test -run TestPagesAgree -bench "${1:-.}" -benchtime "${3:-1s}" -count "${2:-1}" -timeout 3000s . | grep -v '^\(PASS\|ok\|goos\|goarch\|pkg\)' | tee ${4:-/dev/null}
  echo "# load after: $(cut -d' ' -f1-3 /proc/loadavg)"
  ;;
corpus)
  go run ./cmd/pdfcorpus -out "$2" -root "$root"
  ;;
esac
