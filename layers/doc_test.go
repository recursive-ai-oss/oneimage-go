package layers

import (
	"testing"

	"recursiveai.org/go/oneimage/internal/doccheck"
)

// Every exported identifier of the package carries a doc comment.
func TestEveryExportedIdentifierIsDocumented(t *testing.T) {
	missing, err := doccheck.Undocumented(".")
	if err != nil {
		t.Fatal(err)
	}
	for _, m := range missing {
		t.Error(m)
	}
}
