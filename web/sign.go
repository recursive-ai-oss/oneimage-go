package web

import (
	"crypto/hmac"
	"crypto/sha256"
	"crypto/sha512"
	"crypto/subtle"
	"encoding/hex"
	"fmt"
	"hash"
	"net/url"
	"strings"
)

// Algorithm is the hash behind a signed URL's HMAC (RFC 2104).
type Algorithm uint8

// The supported algorithms. HMACSHA256, the zero value, is the default.
const (
	HMACSHA256 Algorithm = iota
	HMACSHA384
	HMACSHA512
)

// String returns the algorithm's lower-case name: "sha256", "sha384" or "sha512".
func (a Algorithm) String() string {
	switch a {
	case HMACSHA256:
		return "sha256"
	case HMACSHA384:
		return "sha384"
	case HMACSHA512:
		return "sha512"
	}
	return fmt.Sprintf("Algorithm(%d)", uint8(a))
}

// ParseAlgorithm reads "sha256", "sha384" or "sha512", ignoring ASCII case and
// an optional dash ("SHA-256").
func ParseAlgorithm(s string) (Algorithm, error) {
	switch webFold(strings.ReplaceAll(s, "-", "")) {
	case "sha256":
		return HMACSHA256, nil
	case "sha384":
		return HMACSHA384, nil
	case "sha512":
		return HMACSHA512, nil
	}
	return 0, fmt.Errorf("web: unknown HMAC algorithm %q", s)
}

func (a Algorithm) newHash() func() hash.Hash {
	switch a {
	case HMACSHA384:
		return sha512.New384
	case HMACSHA512:
		return sha512.New
	}
	return sha256.New
}

// hmacToken returns the HMAC of value under key as lower-case hex. Keys longer
// than the hash's block are hashed first, as RFC 2104 says. An unknown
// algorithm falls back to SHA-256.
func hmacToken(value string, key []byte, alg Algorithm) string {
	m := hmac.New(alg.newHash(), key)
	m.Write([]byte(value))
	return hex.EncodeToString(m.Sum(nil))
}

// SignedText is the text a signature covers: the decoded path, a question mark
// and the raw query string without its hmac parameter, exactly as sent. The
// question mark is there even when the query is empty.
func SignedText(path, query string) string { return path + "?" + query }

// Signer signs and verifies image URLs. A Signer without a key is disabled:
// it signs nothing and accepts everything. The zero value is a disabled
// signer. A Signer is safe for concurrent use.
type Signer struct {
	key []byte
	alg Algorithm
}

// NewSigner returns a Signer for key. An empty key gives a disabled Signer.
// Use at least 32 random bytes; shorter keys are accepted but weak.
func NewSigner(key []byte, alg Algorithm) *Signer {
	if len(key) == 0 {
		return &Signer{}
	}
	return &Signer{key: append([]byte(nil), key...), alg: alg}
}

// Enabled reports whether the signer has a key.
func (s *Signer) Enabled() bool { return s != nil && len(s.key) > 0 }

// Token returns the lower-case hex token for the signed text value.
func (s *Signer) Token(value string) string { return hmacToken(value, s.key, s.alg) }

// Sign appends the hmac parameter to a root-relative URL such as
// "/photos/cat.jpg?width=400". The path is signed in decoded form, as the
// server sees it. A disabled signer returns url unchanged.
func (s *Signer) Sign(rawURL string) string {
	if !s.Enabled() {
		return rawURL
	}
	if i := strings.IndexByte(rawURL, '#'); i >= 0 {
		rawURL = rawURL[:i]
	}
	path, query, _ := strings.Cut(rawURL, "?")
	decoded, err := url.PathUnescape(path)
	if err != nil {
		decoded = path
	}
	tok := s.Token(SignedText(decoded, query))
	if query == "" {
		return path + "?hmac=" + tok
	}
	return path + "?" + query + "&hmac=" + tok
}

// Verify reports whether rawQuery carries one valid hmac parameter for path
// (the decoded request path). A disabled signer accepts every request. The
// token is compared in constant time.
func (s *Signer) Verify(path, rawQuery string) bool {
	if !s.Enabled() {
		return true
	}
	rest, tok, n := splitHMAC(rawQuery)
	return s.verify(path, rest, tok, n)
}

func (s *Signer) verify(path, rest, tok string, n int) bool {
	if n != 1 {
		return false
	}
	want := s.Token(SignedText(path, rest))
	got := webFold(tok)
	return len(got) == len(want) && subtle.ConstantTimeCompare([]byte(got), []byte(want)) == 1
}

// splitHMAC removes every hmac parameter (name compared ignoring ASCII case)
// from a raw query string, keeping the other segments byte for byte. It
// returns the remaining query, the last token and how many hmac parameters
// there were.
func splitHMAC(raw string) (rest, token string, count int) {
	if raw == "" {
		return "", "", 0
	}
	segs := strings.Split(raw, "&")
	kept := segs[:0]
	for _, seg := range segs {
		k, v, _ := strings.Cut(seg, "=")
		if webFold(queryUnescape(k)) == "hmac" {
			count++
			token = queryUnescape(v)
			continue
		}
		kept = append(kept, seg)
	}
	if count == 0 {
		return raw, "", 0
	}
	return strings.Join(kept, "&"), token, count
}

func queryUnescape(s string) string {
	if u, err := url.QueryUnescape(s); err == nil {
		return u
	}
	return s
}

// webFold lower-cases ASCII letters only; the names and keywords of the URL
// language are ASCII, and locale rules must not touch them.
func webFold(s string) string {
	for i := 0; i < len(s); i++ {
		if c := s[i]; c >= 'A' && c <= 'Z' {
			b := []byte(s)
			for j := i; j < len(b); j++ {
				if b[j] >= 'A' && b[j] <= 'Z' {
					b[j] += 'a' - 'A'
				}
			}
			return string(b)
		}
	}
	return s
}
