package secret

import (
	"go/ast"
	"go/parser"
	"go/token"
	"io/fs"
	"maps"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

// revealSites lists every function in production code allowed to call
// Reveal, and how many times; a use outside any function is keyed
// "<file>:<package-level>". Each is a place where a credential must leave
// its String to be used: sent on the wire or handed to a library that needs
// the raw value.
//
// Adding an entry is a statement, made in review, that the revealed value goes
// only to its destination and is not printed, logged or stored on the way.
var revealSites = map[string]int{
	// Sent as the Authorization header of each SCIM request.
	"pkg/aws/scim.go:(*SCIMService).do": 1,

	// Inspected to tell a key from a path, then passed to the file reader.
	"internal/setup/setup.go:ServiceAccountKey": 2,
	// Handed to the Google client and to the SCIM client constructor.
	"internal/setup/setup.go:SyncService": 2,

	// The same two hand-offs in idpscimcli.
	"cmd/idpscimcli/cmd/aws.go:newAWSSCIMService":      1,
	"cmd/idpscimcli/cmd/gws.go:getGWSDirectoryService": 1,
}

// packageLevel names a site outside any function, such as a function literal
// in a package-level variable.
const packageLevel = "<package-level>"

// TestRevealCallSites fails when Reveal is called anywhere not listed in
// revealSites, or when a listed site no longer calls it, so the list stays an
// exact inventory of where credentials are unwrapped.
func TestRevealCallSites(t *testing.T) {
	root, err := filepath.Abs(filepath.Join("..", ".."))
	if err != nil {
		t.Fatalf("module root: %v", err)
	}

	got := map[string]int{}
	fset := token.NewFileSet()

	err = filepath.WalkDir(root, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}

		rel, err := filepath.Rel(root, path)
		if err != nil {
			return err
		}
		rel = filepath.ToSlash(rel)

		if d.IsDir() {
			switch {
			case rel != "." && strings.HasPrefix(d.Name(), "."),
				d.Name() == "testdata", d.Name() == "vendor", rel == "mocks":
				return filepath.SkipDir
			}

			return nil
		}

		if !strings.HasSuffix(rel, ".go") || strings.HasSuffix(rel, "_test.go") {
			return nil
		}

		file, err := parser.ParseFile(fset, path, nil, parser.SkipObjectResolution)
		if err != nil {
			return err
		}

		// Every declaration is inspected, not only function bodies: a
		// package-level `var cmd = &cobra.Command{RunE: func(...) {...}}` is
		// how this repository writes commands. Any selector named Reveal
		// counts, so a method value (f := s.Reveal) is caught as well as a
		// call.
		for _, decl := range file.Decls {
			site := rel + ":" + packageLevel
			if fn, ok := decl.(*ast.FuncDecl); ok {
				site = rel + ":" + funcName(fn)
			}

			ast.Inspect(decl, func(n ast.Node) bool {
				if sel, ok := n.(*ast.SelectorExpr); ok && sel.Sel.Name == "Reveal" {
					got[site]++
				}

				return true
			})
		}

		return nil
	})
	if err != nil {
		t.Fatalf("walk module: %v", err)
	}

	for _, site := range slices.Sorted(maps.Keys(got)) {
		if want, ok := revealSites[site]; !ok {
			t.Errorf("%s calls Reveal %d time(s) but is not in revealSites; add it, with the reason the value cannot reach any output", site, got[site])
		} else if got[site] != want {
			t.Errorf("%s calls Reveal %d time(s), revealSites says %d", site, got[site], want)
		}
	}

	for _, site := range slices.Sorted(maps.Keys(revealSites)) {
		if _, ok := got[site]; !ok {
			t.Errorf("revealSites lists %s, which no longer calls Reveal; remove it", site)
		}
	}
}

// funcName returns "Name" for a function and "(*T).Name" or "(T).Name" for a
// method.
func funcName(fn *ast.FuncDecl) string {
	if fn.Recv == nil || len(fn.Recv.List) == 0 {
		return fn.Name.Name
	}

	recv := fn.Recv.List[0].Type
	if idx, ok := recv.(*ast.IndexExpr); ok { // a generic receiver
		recv = idx.X
	}

	switch r := recv.(type) {
	case *ast.StarExpr:
		if id, ok := r.X.(*ast.Ident); ok {
			return "(*" + id.Name + ")." + fn.Name.Name
		}
	case *ast.Ident:
		return "(" + r.Name + ")." + fn.Name.Name
	}

	return fn.Name.Name
}
