package pdf

import (
	"go/ast"
	"go/parser"
	"go/token"
	"io/fs"
	"strings"
	"testing"

	"recursiveai.org/go/oneimage/internal/doccheck"
)

func TestExportedNamesAreDocumented(t *testing.T) {
	missing, err := doccheck.Undocumented(".")
	if err != nil {
		t.Fatal(err)
	}
	for _, m := range missing {
		t.Errorf("no doc comment: %s", m)
	}
}

// Every exported function and method has an Example, with these stated
// exceptions: a Context twin is shown by the example of the function it
// twins; the text forms of an enumeration by the example of its parser; the
// plain accessors and the closing of a document by the examples that use them.
func TestExportedNamesHaveExamples(t *testing.T) {
	fset := token.NewFileSet()
	pkgs, err := parser.ParseDir(fset, ".", func(fi fs.FileInfo) bool { return true }, 0)
	if err != nil {
		t.Fatal(err)
	}
	examples := map[string]bool{}
	var funcs []string
	for name, pkg := range pkgs {
		for fname, f := range pkg.Files {
			for _, d := range f.Decls {
				fd, ok := d.(*ast.FuncDecl)
				if !ok {
					continue
				}
				switch {
				case strings.HasPrefix(fd.Name.Name, "Example") && strings.HasSuffix(fname, "_test.go"):
					examples[fd.Name.Name] = true
				case !strings.HasSuffix(fname, "_test.go") && !strings.HasSuffix(name, "_test") && fd.Name.IsExported():
					id := fd.Name.Name
					if fd.Recv != nil && len(fd.Recv.List) == 1 {
						rt := fd.Recv.List[0].Type
						if s, ok := rt.(*ast.StarExpr); ok {
							rt = s.X
						}
						if rn := rt.(*ast.Ident).Name; ast.IsExported(rn) {
							id = rn + "_" + id
						} else {
							continue // a method of an unexported type
						}
					}
					funcs = append(funcs, id)
				}
			}
		}
	}
	exempt := map[string]string{
		"Document_Close":            "used by every example that opens a document",
		"Document_NumPages":         "shown by ExampleOpen",
		"Document_NumFrames":        "shown by ExampleOpen",
		"Box_String":                "shown by ExampleWithBox",
		"Annotations_String":        "shown by ExampleParseAnnotations",
		"Box_MarshalText":           "text forms are shown by ExampleParseBox",
		"Box_UnmarshalText":         "text forms are shown by ExampleParseBox",
		"Annotations_MarshalText":   "text forms are shown by ExampleParseAnnotations",
		"Annotations_UnmarshalText": "text forms are shown by ExampleParseAnnotations",
	}
	for _, id := range funcs {
		if examples["Example"+id] || exempt[id] != "" {
			continue
		}
		base := strings.Replace(id, "Context", "", 1)
		if base != id && examples["Example"+base] {
			continue
		}
		t.Errorf("%s has no Example (an Example%s function)", id, id)
	}
}
