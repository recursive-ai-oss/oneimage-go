# Benchmarks

Paired rows of oneimage against the Go standard library, `golang.org/x/image`
and `github.com/disintegration/imaging`. This is a separate module so that the
library itself keeps no dependencies besides its own family; it reaches the
library through a `replace` to the parent directory.

Every row first checks that both sides produce the same result (identical
pixels for lossless formats, a bounded error for lossy ones) and only then
times them. Inputs are generated, not read: `corpus` builds photo-like, flat
user-interface, alpha, 16-bit, paletted and gray images and animations from
fixed seeds, and `go run ./cmd/corpus -out dir` writes them to disk.

```sh
./run.sh 'PNG|JPEG' 6 1s out.txt      # regexp, repetitions, time per run, results file
benchstat -col /impl out.txt          # one column per implementation
```

Sub-benchmark names carry `impl=...`. `GOMAXPROCS` defaults to 8 in `run.sh`.
The encoders and some decoders use several goroutines (their output does not
depend on the count), so compare at the core count you care about. The
standard library's JPEG decoder returns YCbCr without converting to RGB, which
oneimage's decoder always does; `impl=stdlib+rgba` adds that conversion.
