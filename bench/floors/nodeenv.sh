# Environment for node runs: caches under the workspace, onefont in the sibling
# workspace (override with ONEFONT_GO).
W=$PWD
while [ ! -f "$W/go.mod" ] || [ ! -d "$W/bench" ]; do W=$(dirname "$W"); done
export GOTOOLCHAIN=local GOFLAGS=-p=4 GOCACHE=$W/.cache/gocache GOMODCACHE=$HOME/.cache/g26mod TMPDIR=$W/.cache/tmp
mkdir -p "$TMPDIR"
ONEFONT_GO=${ONEFONT_GO:-$(dirname "$W")/recursive-ai-oss__onefont__go__onefont-go}
cat > "$W/.cache/go.work" <<EOW
go 1.24
use (
	$W
	$W/bench
	$ONEFONT_GO
)
EOW
export GOWORK=$W/.cache/go.work
