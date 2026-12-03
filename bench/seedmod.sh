#!/bin/bash
# The library requires onepdf at a pseudo-version of a module that is not
# published yet. A workspace that holds a checkout of it (ONEPDF_GO) supplies
# the code, but the go command still wants that version's go.mod while it
# loads packages of other modules, so this puts the checkout's go.mod in the
# module cache under the required version. Usage: seedmod.sh (needs ONEPDF_GO).
set -e
root=$(cd "$(dirname "$0")/.." && pwd)
ver=$(awk '$1 == "recursiveai.org/go/onepdf" {print $2}' "$root/go.mod")
[ -n "$ver" ] || exit 0
dir=$(go env GOMODCACHE)/cache/download/recursiveai.org/go/onepdf/@v
mkdir -p "$dir"
[ -f "$dir/$ver.mod" ] || cp "${ONEPDF_GO:?set ONEPDF_GO}/go.mod" "$dir/$ver.mod"
[ -f "$dir/$ver.info" ] || printf '{"Version":"%s","Time":"2026-01-01T00:00:00Z"}\n' "$ver" > "$dir/$ver.info"
