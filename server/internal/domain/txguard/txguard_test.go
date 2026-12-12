package txguard_test

import (
	"go/ast"
	"go/parser"
	"go/token"
	"io/fs"
	"path/filepath"
	"strings"
	"testing"
)

func usesPool(n ast.Node) bool {
	found := false
	ast.Inspect(n, func(n ast.Node) bool {
		if _, ok := n.(*ast.FuncLit); ok {
			return false
		}
		if sel, ok := n.(*ast.SelectorExpr); ok {
			if id, ok := sel.X.(*ast.Ident); ok && id.Name == "svc" && sel.Sel.Name == "store" {
				found = true
			}
		}
		return !found
	})
	return found
}

func svcCalls(n ast.Node) []string {
	var out []string
	ast.Inspect(n, func(n ast.Node) bool {
		if _, ok := n.(*ast.FuncLit); ok {
			return false
		}
		if call, ok := n.(*ast.CallExpr); ok {
			if sel, ok := call.Fun.(*ast.SelectorExpr); ok {
				if id, ok := sel.X.(*ast.Ident); ok && id.Name == "svc" {
					out = append(out, sel.Sel.Name)
				}
			}
		}
		return true
	})
	return out
}

func TestNoPoolConnectionInsideATransaction(t *testing.T) {
	packages := map[string][]*ast.File{}
	fset := token.NewFileSet()
	err := filepath.WalkDir("..", func(path string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() || !strings.HasSuffix(path, ".go") || strings.HasSuffix(path, "_test.go") {
			return err
		}
		f, err := parser.ParseFile(fset, path, nil, 0)
		if err != nil {
			return err
		}
		packages[filepath.Dir(path)] = append(packages[filepath.Dir(path)], f)
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	checked := 0
	for dir, files := range packages {
		methods := map[string]*ast.BlockStmt{}
		for _, f := range files {
			for _, decl := range f.Decls {
				fn, ok := decl.(*ast.FuncDecl)
				if ok && fn.Recv != nil && len(fn.Recv.List) == 1 && len(fn.Recv.List[0].Names) == 1 && fn.Recv.List[0].Names[0].Name == "svc" {
					methods[fn.Name.Name] = fn.Body
				}
			}
		}
		pool := map[string]bool{}
		for name, body := range methods {
			pool[name] = usesPool(body)
		}
		for changed := true; changed; {
			changed = false
			for name, body := range methods {
				if pool[name] {
					continue
				}
				for _, c := range svcCalls(body) {
					if pool[c] {
						pool[name], changed = true, true
						break
					}
				}
			}
		}
		for _, f := range files {
			ast.Inspect(f, func(n ast.Node) bool {
				call, ok := n.(*ast.CallExpr)
				if !ok || len(call.Args) != 3 {
					return true
				}
				sel, ok := call.Fun.(*ast.SelectorExpr)
				if !ok || sel.Sel.Name != "InTx" {
					return true
				}
				lit, ok := call.Args[2].(*ast.FuncLit)
				if !ok {
					return true
				}
				checked++
				pos := fset.Position(call.Pos())
				if usesPool(lit.Body) {
					t.Errorf("%s: a transaction uses svc.store; use the tx it was handed", pos)
				}
				for _, c := range svcCalls(lit.Body) {
					if pool[c] {
						t.Errorf("%s: a transaction calls svc.%s, which takes another pool connection; pass the tx", pos, c)
					}
				}
				return true
			})
		}
		_ = dir
	}
	if checked == 0 {
		t.Fatal("no transactions found: the scan is looking in the wrong place")
	}
}
