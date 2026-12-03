# Environment for node runs: caches under the workspace, onefont next to it.
W=$PWD
while [ ! -f "$W/go.mod" ] || [ ! -d "$W/bench" ]; do W=$(dirname "$W"); done
export GOTOOLCHAIN=local GOFLAGS=-p=4 GOCACHE=$W/.cache/gocache GOMODCACHE=$HOME/.cache/g26mod TMPDIR=$W/.cache/tmp
mkdir -p "$TMPDIR"
cat > "$W/.cache/go.work" <<EOW
go 1.24
use (
	$W
	$W/bench
	${ONEFONT_GO:-$HOME/alera-nodes/node-home/workspaces/recursive-ai-oss__onefont__go__onefont-go}
)
EOW
export GOWORK=$W/.cache/go.work
