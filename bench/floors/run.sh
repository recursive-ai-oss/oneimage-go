#!/bin/bash
# Floor timings of the published C# package for the rows that have no pure-Go
# competitor. Run from the bench directory: floors/run.sh <degree> [row ...]
# Needs the .NET SDK on PATH and nuget.org access for the package restore.
set -e
cd "$(dirname "$0")/.."
export GOTOOLCHAIN=${GOTOOLCHAIN:-local}
IN=$(realpath -m "${FLOOR_IN:-.cache/floor-in}")
mkdir -p "$IN"
[ -f "$IN/drawing.emf" ] || GOWORK=off go run ./cmd/corpus -out "$IN" >/dev/null
[ -f "$IN/vector.pdf" ] || bash pdf/run.sh corpus "$IN"
cd floors/csharp
DEGREE=${1:-4}
shift || true
dotnet run -c Release -- "$IN" "$DEGREE" "$@"
