package main

import (
	"go/ast"
	"go/parser"
	"go/token"
	"os"
	"strings"
)

// guardBlock is one `if recv == nil { ... }` at the head of a method, with the
// byte range of the block so it can be removed exactly.
type guardBlock struct {
	entry
	Start int // byte offset of the `if`
	End   int // byte offset just past the closing brace
	Src   string
}

// scanGuards finds the leading nil guards in one file.
//
// "Leading" means the first statement of the method body. A guard further down
// is a different thing (a defensive check on a field), and removing it is a
// different experiment, so it is out of scope here.
func scanGuards(path string) ([]guardBlock, error) {
	src, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	text := string(src)
	// Generated files carry their guards as protobuf boilerplate, not as
	// claims this repo makes, so they are out of scope. The marker must be in
	// the first few lines: the Go convention puts it there, and a file that
	// merely mentions the phrase in prose is not generated.
	if isGenerated(text) {
		return nil, nil
	}
	fset := token.NewFileSet()
	f, err := parser.ParseFile(fset, path, src, 0)
	if err != nil {
		return nil, err
	}

	var out []guardBlock
	for _, d := range f.Decls {
		fn, ok := d.(*ast.FuncDecl)
		if !ok || fn.Recv == nil || len(fn.Recv.List) == 0 || fn.Body == nil {
			continue
		}
		if len(fn.Body.List) == 0 {
			continue
		}
		ifs, ok := fn.Body.List[0].(*ast.IfStmt)
		if !ok || ifs.Init != nil || ifs.Else != nil {
			continue
		}
		be, ok := ifs.Cond.(*ast.BinaryExpr)
		if !ok || be.Op != token.EQL {
			continue
		}
		nilIdent, ok := be.Y.(*ast.Ident)
		if !ok || nilIdent.Name != "nil" {
			continue
		}
		recvIdent, ok := be.X.(*ast.Ident)
		if !ok {
			continue
		}
		if !isReceiverName(fn, recvIdent.Name) {
			continue
		}
		recvType := receiverType(fn.Recv.List[0].Type)

		start := fset.Position(ifs.Pos()).Offset
		end := fset.Position(ifs.End()).Offset
		// swallow the newline that ends the block so removal leaves no blank hole
		if end < len(text) && text[end] == '\n' {
			end++
		}
		out = append(out, guardBlock{
			entry: entry{
				File:   path,
				Line:   fset.Position(fn.Pos()).Line,
				Recv:   recvType,
				Method: fn.Name.Name,
			},
			Start: start,
			End:   end,
			Src:   text,
		})
	}
	return out, nil
}

// isGenerated reports whether the file carries the Go generated-code marker in
// its header.
func isGenerated(text string) bool {
	head := text
	if len(head) > 2000 {
		head = head[:2000]
	}
	return strings.Contains(head, "Code generated") && strings.Contains(head, "DO NOT EDIT")
}

func isReceiverName(fn *ast.FuncDecl, name string) bool {
	for _, n := range fn.Recv.List[0].Names {
		if n.Name == name {
			return true
		}
	}
	return false
}

func receiverType(e ast.Expr) string {
	switch t := e.(type) {
	case *ast.StarExpr:
		if id, ok := t.X.(*ast.Ident); ok {
			return id.Name
		}
	case *ast.Ident:
		return t.Name
	}
	return "?"
}

// testsConstructNil reports whether any test file in dir mentions a nil value
// of the given type. It is a LOWER BOUND on protection: a test that builds the
// nil through a variable or a helper is not seen here.
func testsConstructNil(testFiles []string, typeName string) bool {
	needles := []string{
		"(*" + typeName + ")(nil)",
		"*" + typeName + "(nil)",
	}
	for _, f := range testFiles {
		src, err := os.ReadFile(f)
		if err != nil {
			continue
		}
		s := string(src)
		for _, n := range needles {
			if strings.Contains(s, n) {
				return true
			}
		}
	}
	return false
}

func min(a, b int) int {
	if a < b {
		return a
	}
	return b
}
