package oneimage

import (
	"go/ast"
	"go/parser"
	"go/token"
	"io/fs"
	"strings"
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

// opCtorName is the exported constructor that makes the operation called
// name in a descriptor ("gaussian_blur" is GaussianBlur).
func opCtorName(name string) string {
	switch name {
	case "thumbnail":
		return "ThumbnailOp"
	case "dither":
		return "DitherToPalette"
	}
	var b []byte
	up := true
	for i := 0; i < len(name); i++ {
		c := name[i]
		if c == '_' {
			up = true
			continue
		}
		if up && 'a' <= c && c <= 'z' {
			c -= 32
		}
		up = false
		b = append(b, c)
	}
	return string(b)
}

// Every option an operation can be given lists, in its doc comment, the
// operations that read it, and opReads (which Describe uses to report ignored
// options) agrees with the comments.
func TestOpOptionDocsNameTheirOperations(t *testing.T) {
	fset := token.NewFileSet()
	pkgs, err := parser.ParseDir(fset, ".", func(fi fs.FileInfo) bool { return !strings.HasSuffix(fi.Name(), "_test.go") }, parser.ParseComments)
	if err != nil {
		t.Fatal(err)
	}
	found := map[string]bool{}
	for _, pkg := range pkgs {
		for _, f := range pkg.Files {
			for _, d := range f.Decls {
				fd, ok := d.(*ast.FuncDecl)
				if !ok || fd.Recv != nil || !strings.HasPrefix(fd.Name.Name, "With") || fd.Type.Results == nil || len(fd.Type.Results.List) != 1 {
					continue
				}
				if id, ok := fd.Type.Results.List[0].Type.(*ast.Ident); !ok || id.Name != "OpOption" {
					continue
				}
				name := fd.Name.Name
				found[name] = true
				reads, ok := opReads[name]
				if !ok {
					t.Errorf("%s is missing from opReads", name)
					continue
				}
				if fd.Doc == nil {
					t.Errorf("%s has no doc comment", name)
					continue
				}
				doc := fd.Doc.Text()
				for _, op := range reads {
					if !strings.Contains(doc, opCtorName(op)) {
						t.Errorf("%s: the doc comment does not name %s, which reads it", name, opCtorName(op))
					}
				}
				if len(reads) == 1 {
					first := doc
					if i := strings.Index(doc, ". "); i >= 0 {
						first = doc[:i]
					}
					if !strings.Contains(first, opCtorName(reads[0])) {
						t.Errorf("%s: a single-operation option names its operation in the first sentence", name)
					}
				}
			}
		}
	}
	for name := range opReads {
		if !found[name] {
			t.Errorf("opReads names %s, which is not an OpOption", name)
		}
	}
}
