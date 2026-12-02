#!/bin/sh
# Fetches the ITU-T T.803 conformance codestreams and their reference decodes
# from the public openjpeg-data repository into DIR (default ./jpxconf).
# They are not redistributed here: their notice allows use for testing
# conformance to the standard and requires the notice to travel with copies,
# and the COPYRIGHT file is fetched next to them.
# Run the check with:
#   ONEIMAGE_JPX_CONFORMANCE=DIR go test -run TestConformance -v ./internal/jpx
set -e
DIR=${1:-jpxconf}
BASE=https://raw.githubusercontent.com/uclouvain/openjpeg-data/master
mkdir -p "$DIR"
get() { [ -s "$DIR/$2" ] || curl -sfL -m 60 -o "$DIR/$2" "$BASE/$1/$2"; }
get input/conformance COPYRIGHT
for i in 01 02 03 04 05 06 07 08 09 10 11 12 13 14 15 16; do get input/conformance p0_$i.j2k; done
for i in 01 02 03 04 05 06 07; do get input/conformance p1_$i.j2k; done
for f in c0p0_01 c0p0_02 c0p0_03r0 c0p0_03r1 c0p0_04 c0p0_05 c0p0_06 c0p0_07 c0p0_08 c0p0_09 c0p0_10 \
  c0p0_11 c0p0_12 c0p0_13 c0p0_14 c0p0_15r0 c0p0_15r1 c0p0_16 c0p1_01 c0p1_02 c0p1_03 c0p1_04r0 \
  c0p1_04r3 c0p1_05 c0p1_06 c0p1_07; do get baseline/conformance $f.pgx; done
for f in c1p0_01_0 c1p0_02_0 c1p0_03_0 c1p0_04_0 c1p0_04_1 c1p0_04_2 c1p0_05_0 c1p0_05_1 c1p0_05_2 c1p0_05_3 \
  c1p0_06_0 c1p0_06_1 c1p0_06_2 c1p0_06_3 c1p0_07_0 c1p0_07_1 c1p0_07_2 c1p0_08_0 c1p0_08_1 c1p0_08_2 \
  c1p0_09_0 c1p0_10_0 c1p0_10_1 c1p0_10_2 c1p0_11_0 c1p0_12_0 c1p0_13_0 c1p0_13_1 c1p0_13_2 c1p0_13_3 \
  c1p0_14_0 c1p0_14_1 c1p0_14_2 c1p0_15_0 c1p0_16_0 c1p1_01_0 c1p1_02_0 c1p1_02_1 c1p1_02_2 c1p1_03_0 \
  c1p1_03_1 c1p1_03_2 c1p1_03_3 c1p1_04_0 c1p1_05_0 c1p1_05_1 c1p1_05_2 c1p1_06_0 c1p1_06_1 c1p1_06_2 \
  c1p1_07_0 c1p1_07_1; do get baseline/conformance $f.pgx; done
for f in a1_mono a2_colr a3_mono a4_colr a5_mono a6_mono_colr b1_mono b2_mono b3_mono c1_mono c2_mono \
  d1_colr d2_colr e1_colr e2_colr f1_mono f2_mono g1_colr g2_colr g3_colr g4_colr; do get input/conformance $f.j2c; done
for f in file1 file2 file3 file4 file5 file6 file7 file8 file9 subsampling_1 subsampling_2 zoo1 zoo2; do get input/conformance $f.jp2; done
echo done
