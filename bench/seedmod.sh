#!/bin/bash
# Only for a library that requires onepdf and its fonts module at
# pseudo-versions of commits that are not tagged: it does nothing for tagged
# versions, which the module proxy serves. A workspace that holds checkouts of them
# (ONEPDF_GO) supplies the code, but the go command still wants those
# versions' go.mod files while it loads packages of other modules, so this puts
# the checkouts' go.mod files in the module cache under the required versions.
# Usage: seedmod.sh (needs ONEPDF_GO).
set -e
root=$(cd "$(dirname "$0")/.." && pwd)
cache=$(go env GOMODCACHE)/cache/download
for mod in onepdf onepdf/fonts; do
  ver=$(awk -v m="recursiveai.org/go/$mod" '$1 == m {print $2}' "$root/go.mod")
  case "$ver" in v0.0.0-*) ;; *) continue ;; esac
  dir=$cache/recursiveai.org/go/$mod/@v
  mkdir -p "$dir"
  [ -f "$dir/$ver.mod" ] || cp "${ONEPDF_GO:?set ONEPDF_GO}/${mod#onepdf}/go.mod" "$dir/$ver.mod"
  [ -f "$dir/$ver.info" ] || printf '{"Version":"%s","Time":"2026-01-01T00:00:00Z"}\n' "$ver" > "$dir/$ver.info"
done
# The fonts module names the onepdf version it was written against.
for f in "$cache"/recursiveai.org/go/onepdf/fonts/@v/*.mod; do
  ver=$(awk '$1 == "recursiveai.org/go/onepdf" || ($1 == "require" && $2 == "recursiveai.org/go/onepdf") {print $NF}' "$f")
  case "$ver" in v0.0.0-*) ;; *) continue ;; esac
  dir=$cache/recursiveai.org/go/onepdf/@v
  [ -f "$dir/$ver.mod" ] || cp "$ONEPDF_GO/go.mod" "$dir/$ver.mod"
  [ -f "$dir/$ver.info" ] || printf '{"Version":"%s","Time":"2026-01-01T00:00:00Z"}\n' "$ver" > "$dir/$ver.info"
done
