package main

import (
	"os"
	"testing"
)

// TestCommittedProfileMatches regenerates the profile and compares it with the
// committed one. Floating-point fusing on some architectures may move a table
// entry by a step, so entries may differ by 2; the sizes and layout must match.
func TestCommittedProfileMatches(t *testing.T) {
	if testing.Short() {
		t.Skip("regenerating takes about ten seconds")
	}
	f, err := os.Open("data/FOGRA39.txt")
	if err != nil {
		t.Fatal(err)
	}
	ps, err := readData(f)
	f.Close()
	if err != nil {
		t.Fatal(err)
	}
	got, st, err := Generate(ps)
	if err != nil {
		t.Fatal(err)
	}
	if st.TableMax > 4 || st.TableMean > 1.5 {
		t.Errorf("the table is %.2f dE76 on average and %.2f at worst from the measurements", st.TableMean, st.TableMax)
	}
	want, err := os.ReadFile("../../internal/icc/data/generic_cmyk.icc")
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != len(want) {
		t.Fatalf("generated %d bytes, committed %d", len(got), len(want))
	}
	bad := 0
	for i := range got {
		if d := int(got[i]) - int(want[i]); d > 2 || d < -2 {
			bad++
		}
	}
	if bad > len(got)/1000 {
		t.Errorf("%d bytes differ by more than 2; regenerate with go run .", bad)
	}
}
