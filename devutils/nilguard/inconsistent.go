package main

import (
	"encoding/json"
	"fmt"
	"go/ast"
	"go/parser"
	"go/token"
	"os"
	"path/filepath"
	"sort"
	"strings"
)

// method is one pointer-receiver method and whether it opens with a nil guard.
type method struct {
	File       string `json:"file"`
	Line       int    `json:"line"`
	Recv       string `json:"recv"`
	Name       string `json:"name"`
	Unexported bool   `json:"unexported"`
	Guarded    bool   `json:"guarded"`
	FirstStmt  string `json:"first_stmt"`
	// Deref is set when the body mentions the receiver outside a guard, i.e.
	// the method cannot run on a nil receiver at all.
	Deref bool `json:"deref"`
	// NilCheckedAnywhere is set when the body tests the receiver against nil
	// somewhere other than the leading statement, e.g. `return r != nil && ...`.
	NilCheckedAnywhere bool `json:"nil_checked_anywhere,omitempty"`
}

// typeReport is one receiver type across a package.
type typeReport struct {
	Pkg       string `json:"pkg"`
	Type      string `json:"type"`
	Guarded   int    `json:"guarded"`
	Unguarded int    `json:"unguarded"`
	// Suspect lists the unguarded methods of a type that is otherwise guarded.
	// That is the shape a forgotten guard takes: every sibling answers a nil
	// receiver, so a caller learns to rely on it, and the one method that does
	// not panics.
	Suspect []method `json:"suspect,omitempty"`
}

// scanMethods reads every pointer-receiver method in one file.
func scanMethods(path string) ([]method, error) {
	src, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	text := string(src)
	if isGenerated(text) {
		return nil, nil
	}
	fset := token.NewFileSet()
	f, err := parser.ParseFile(fset, path, src, parser.ParseComments)
	if err != nil {
		return nil, err
	}
	var out []method
	for _, d := range f.Decls {
		fn, ok := d.(*ast.FuncDecl)
		if !ok || fn.Recv == nil || len(fn.Recv.List) == 0 || fn.Body == nil {
			continue
		}
		// Pointer receivers only: a value receiver cannot be nil.
		star, ok := fn.Recv.List[0].Type.(*ast.StarExpr)
		if !ok {
			continue
		}
		id, ok := star.X.(*ast.Ident)
		if !ok {
			continue
		}
		recvNames := map[string]bool{}
		for _, n := range fn.Recv.List[0].Names {
			recvNames[n.Name] = true
		}
		m := method{
			File:       path,
			Line:       fset.Position(fn.Pos()).Line,
			Recv:       id.Name,
			Name:       fn.Name.Name,
			Unexported: !ast.IsExported(fn.Name.Name),
			Guarded:    hasLeadingNilGuard(fn, recvNames),
		}
		if len(fn.Body.List) > 0 {
			m.FirstStmt = firstStatementText(fset, text, fn.Body.List[0])
		}
		m.Deref = usesReceiver(fn, recvNames)
		m.NilCheckedAnywhere = !m.Guarded && mentionsNilCheck(fn, recvNames)
		out = append(out, m)
	}
	return out, nil
}

// mentionsNilCheck reports whether the body tests the receiver against nil
// anywhere, not only as the leading statement.
//
// Two idioms in this tree put the check in an expression rather than a block:
//
//	func (r *RemoteModel) Attached() bool { return r != nil && r.attachedEngine }
//	func (r *RemoteModel) SetAttached(a bool) { if r != nil { r.attachedEngine = a } }
//
// Both are nil-safe, and both are missed by a leading-`if == nil` matcher.
func mentionsNilCheck(fn *ast.FuncDecl, recv map[string]bool) bool {
	found := false
	ast.Inspect(fn.Body, func(n ast.Node) bool {
		if found {
			return false
		}
		be, ok := n.(*ast.BinaryExpr)
		if !ok {
			return true
		}
		if be.Op != token.EQL && be.Op != token.NEQ {
			return true
		}
		x, xok := be.X.(*ast.Ident)
		y, yok := be.Y.(*ast.Ident)
		if xok && yok {
			if (x.Name == "nil" && recv[y.Name]) || (y.Name == "nil" && recv[x.Name]) {
				found = true
			}
		}
		return true
	})
	return found
}

// hasLeadingNilGuard reports whether the body opens with a nil check on the
// receiver, in any of the forms this tree uses:
//
//	if recv == nil { ... }                       the plain guard
//	if recv == nil || somethingElse { ... }      a compound guard
//	if recv != nil { ... } else { return ... }   (not used here, but safe)
//
// The compound form is the common one and the reason a `==`-only matcher
// over-reports: `if p == nil || modelID == ""` protects the receiver exactly
// as well as the plain form.
func hasLeadingNilGuard(fn *ast.FuncDecl, recv map[string]bool) bool {
	if len(fn.Body.List) == 0 {
		return false
	}
	ifs, ok := fn.Body.List[0].(*ast.IfStmt)
	if !ok || ifs.Cond == nil {
		return false
	}
	return condChecksNil(ifs.Cond, recv)
}

// condChecksNil walks a condition looking for `recv == nil` on either side of
// an `||` / `&&` chain.
func condChecksNil(expr ast.Expr, recv map[string]bool) bool {
	switch e := expr.(type) {
	case *ast.ParenExpr:
		return condChecksNil(e.X, recv)
	case *ast.BinaryExpr:
		if e.Op == token.LOR || e.Op == token.LAND {
			return condChecksNil(e.X, recv) || condChecksNil(e.Y, recv)
		}
		if e.Op != token.EQL && e.Op != token.NEQ {
			return false
		}
		x, xok := e.X.(*ast.Ident)
		y, yok := e.Y.(*ast.Ident)
		if !xok || !yok {
			return false
		}
		if x.Name == "nil" && recv[y.Name] {
			return true
		}
		if y.Name == "nil" && recv[x.Name] {
			return true
		}
	}
	return false
}

// usesReceiver reports whether the body DEREFERENCES the receiver: `recv.x`,
// `&recv.x`, `recv.method(...)` on the receiver's own method set.
//
// A method that only forwards the receiver as an argument — `return
// other.Thing(m.conversation)` — cannot panic on a nil receiver, because
// nothing is loaded through it. Those are the bulk of a big type's surface and
// they are not defects, so counting them would drown the report.
func usesReceiver(fn *ast.FuncDecl, recv map[string]bool) bool {
	found := false
	ast.Inspect(fn.Body, func(n ast.Node) bool {
		if found {
			return false
		}
		sel, ok := n.(*ast.SelectorExpr)
		if !ok {
			return true
		}
		if id, ok := sel.X.(*ast.Ident); ok && recv[id.Name] {
			found = true
			return false
		}
		return true
	})
	return found
}

// firstStatementText renders a statement's first line for the report, so a
// reader can see what the method does before touching the receiver.
// trunc shortens a string for a one-line report.
func trunc(s string, n int) string {
	if len(s) <= n {
		return s
	}
	return s[:n] + "…"
}

func firstStatementText(fset *token.FileSet, src string, s ast.Stmt) string {
	start := fset.Position(s.Pos()).Offset
	end := fset.Position(s.End()).Offset
	if start < 0 || end > len(src) || end <= start {
		return ""
	}
	line := src[start:end]
	if i := strings.IndexByte(line, '\n'); i >= 0 {
		line = line[:i]
	}
	return strings.TrimSpace(line)
}

// reachableFromExported returns the names of methods that an exported method
// calls (one level deep). An unexported method on that list is part of the
// public surface's call graph, so a nil reaching the surface reaches it too.
//
// One level is deliberate: it catches the dispatch shape (HandleKey ->
// handleFormKey) without pretending to be a whole-program analysis.
func reachableFromExported(ms []method) map[string]bool {
	called := map[string]bool{}
	for _, m := range ms {
		if m.Unexported {
			continue
		}
		src, err := os.ReadFile(m.File)
		if err != nil {
			continue
		}
		fset := token.NewFileSet()
		f, err := parser.ParseFile(fset, m.File, src, 0)
		if err != nil {
			continue
		}
		for _, d := range f.Decls {
			fn, ok := d.(*ast.FuncDecl)
			if !ok || fn.Name.Name != m.Name || fn.Body == nil {
				continue
			}
			ast.Inspect(fn.Body, func(n ast.Node) bool {
				call, ok := n.(*ast.CallExpr)
				if !ok {
					return true
				}
				if sel, ok := call.Fun.(*ast.SelectorExpr); ok {
					called[sel.Sel.Name] = true
				} else if id, ok := call.Fun.(*ast.Ident); ok {
					called[id.Name] = true
				}
				return true
			})
		}
	}
	return called
}

// runInconsistent finds receiver types that guard most of their methods but not
// all of them.
//
// This is the check that a per-guard audit cannot make: `nilguard list` and
// `mutate` only look at methods that *have* a guard, so a method that never had
// one is invisible to both. A type where eleven of twelve methods answer a nil
// receiver teaches callers that nil is safe; the twelfth panics. That is
// exactly how providerpanel's handleFormKey was found.
func runInconsistent(pkgs []string, asJSON bool, minGuarded int) {
	root := moduleRoot()
	if len(pkgs) == 0 {
		pkgs = []string{"./..."}
	}
	files, err := filesFor(root, pkgs, false)
	if err != nil {
		fmt.Fprintln(os.Stderr, "nilguard:", err)
		os.Exit(1)
	}

	// group by package dir
	byPkg := map[string]map[string][]method{}
	for _, f := range files {
		ms, err := scanMethods(f)
		if err != nil {
			continue
		}
		dir := filepath.Dir(f)
		if byPkg[dir] == nil {
			byPkg[dir] = map[string][]method{}
		}
		for _, m := range ms {
			byPkg[dir][m.Recv] = append(byPkg[dir][m.Recv], m)
		}
	}

	var reports []typeReport
	for dir, types := range byPkg {
		for tname, ms := range types {
			r := typeReport{Pkg: rel(root, dir), Type: tname}
			for _, m := range ms {
				if m.Guarded {
					r.Guarded++
				} else {
					r.Unguarded++
				}
			}
			// The type has to establish the convention before a deviation is
			// interesting, and the deviation has to be a method that actually
			// touches the receiver — otherwise there is nothing to panic on.
			// Only exported methods are suspects. An unexported helper is called
			// by its own package, which already holds a live receiver; the
			// convention a caller relies on is the one the exported surface
			// establishes. handleFormKey was unexported but reached from an
			// exported entry point (HandleKey), which is why it still qualified —
			// see the reachability pass below.
			if r.Guarded >= minGuarded && r.Unguarded > 0 {
				reachable := reachableFromExported(ms)
				for _, m := range ms {
					if m.Guarded || !m.Deref || m.NilCheckedAnywhere {
						continue
					}
					// An unexported method is only a suspect when an exported
					// method calls it directly. Deeper than one hop the call
					// graph stops telling us anything useful: a renderer's
					// helpers are called with a receiver the caller already
					// knows is live.
					if m.Unexported && !reachable[m.Name] {
						continue
					}
					// A `...Locked` method documents "the caller holds the
					// lock" in its name; it is never handed a nil, and adding
					// a nil guard to it would suggest the lock is optional.
					if strings.HasSuffix(m.Name, "Locked") {
						continue
					}
					r.Suspect = append(r.Suspect, m)
				}
			}
			if len(r.Suspect) > 0 {
				sort.Slice(r.Suspect, func(i, j int) bool {
					if r.Suspect[i].File != r.Suspect[j].File {
						return r.Suspect[i].File < r.Suspect[j].File
					}
					return r.Suspect[i].Line < r.Suspect[j].Line
				})
				reports = append(reports, r)
			}
		}
	}

	sort.Slice(reports, func(i, j int) bool {
		if len(reports[i].Suspect) != len(reports[j].Suspect) {
			return len(reports[i].Suspect) > len(reports[j].Suspect)
		}
		if reports[i].Guarded != reports[j].Guarded {
			return reports[i].Guarded > reports[j].Guarded
		}
		if reports[i].Pkg != reports[j].Pkg {
			return reports[i].Pkg < reports[j].Pkg
		}
		return reports[i].Type < reports[j].Type
	})

	if asJSON {
		enc := json.NewEncoder(os.Stdout)
		enc.SetIndent("", " ")
		_ = enc.Encode(reports)
		return
	}

	total := 0
	for _, r := range reports {
		total += len(r.Suspect)
	}
	fmt.Printf("receiver types with a guard convention and at least one method without a guard: %d\n", len(reports))
	fmt.Printf("unguarded methods on those types (touch the receiver): %d\n\n", total)
	fmt.Printf("%-44s %-24s %5s %5s\n", "package", "type", "guard", "miss")
	for _, r := range reports {
		fmt.Printf("%-44s %-24s %5d %5d\n", r.Pkg, r.Type, r.Guarded, len(r.Suspect))
		for _, m := range r.Suspect {
			fmt.Printf("    %s:%d  %s   first: %s\n",
				filepath.Base(m.File), m.Line, m.Name, trunc(m.FirstStmt, 60))
		}
	}
	if total > 0 {
		fmt.Fprintf(os.Stderr,
			"\nA miss is a method that touches the receiver while its siblings answer a\n"+
				"nil receiver. Either it needs the guard, or the type does not promise nil\n"+
				"safety and the other guards are the thing to question.\n")
	}
}
