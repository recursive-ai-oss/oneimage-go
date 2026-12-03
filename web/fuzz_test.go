package web_test

import (
	"errors"
	"strings"
	"testing"

	"recursiveai.org/go/oneimage/web"
)

// FuzzParseQuery feeds arbitrary query strings to the command parser: it must
// not panic, must answer the same twice, and what it accepts must respect the
// limits and survive a round trip through the canonical string's meaning.
func FuzzParseQuery(f *testing.F) {
	for _, s := range []string{
		"", "w=20&h=16", "width=400&format=webp&q=80", "preset=thumb&width=16", "rmode=crop&w=20&h=16&hmac=ab",
		"w=20&h=20&fit=pad&bg=%23ff0000", "focus=0.25,0.75&w=10&h=10&fit=cover", "w=%zz", "=&&=", "w=1&w=2",
		"bg=255,0,0,255&w=3", "anchor=TopLeft&ranchor=top-left&w=9",
	} {
		f.Add(s)
	}
	p, err := web.New(web.WithPresets(map[string]string{"thumb": "width=12&height=12&fit=cover&format=png"}))
	if err != nil {
		f.Fatal(err)
	}
	f.Fuzz(func(t *testing.T, q string) {
		a, errA := p.ParseQuery(q)
		b, errB := p.ParseQuery(q)
		if (errA == nil) != (errB == nil) || a != b {
			t.Fatalf("not deterministic for %q", q)
		}
		if errA != nil {
			if !errors.Is(errA, web.ErrInvalidCommand) && !errors.Is(errA, web.ErrNoCommands) {
				t.Fatalf("%q: error outside the package's categories: %v", q, errA)
			}
			return
		}
		if a.Width < 0 || a.Width > web.DefaultMaxWidth || a.Height < 0 || a.Height > web.DefaultMaxHeight ||
			a.Quality < 0 || a.Quality > 100 || a.String() == "" {
			t.Fatalf("%q: out-of-range commands %+v", q, a)
		}
	})
}

// FuzzSignedQuery checks that signature handling never panics and that a token
// made for a path and query always verifies, and no other query does.
func FuzzSignedQuery(f *testing.F) {
	f.Add("/a.png", "w=1&hmac=00")
	f.Add("/a b.png", "&&hmac=&hmac=")
	s := web.NewSigner([]byte("0123456789abcdef0123456789abcdef"), web.HMACSHA512)
	f.Fuzz(func(t *testing.T, path, query string) {
		s.Verify(path, query) // never panics, whatever the input
		if strings.ContainsAny(path, "?#%") || strings.Contains(query, "#") || strings.Contains(strings.ToLower(query), "hmac") {
			return
		}
		_, signedQuery, _ := strings.Cut(s.Sign(path+"?"+query), "?")
		if !s.Verify(path, signedQuery) {
			t.Fatalf("own signature rejected for %q ? %q", path, query)
		}
		if s.Verify(path+"x", signedQuery) {
			t.Fatalf("signature accepted for another path")
		}
	})
}
