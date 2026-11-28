// nilguard — find nil-receiver guards that no test protects.
//
// A method that opens with `if recv == nil { ... }` is asserting a rule: "a
// nil receiver is a valid value here". That rule lives in a comment and in
// the guard, and nothing in the test suite necessarily holds it. This tool
// measures that gap two ways:
//
//	nilguard list [pkg...]   list every guard, marking the ones whose package
//	                         has no test that constructs a nil receiver.
//	                         Static, fast, and a LOWER BOUND: a test can build
//	                         a nil receiver through a variable the pattern
//	                         does not see.
//
//	nilguard mutate [pkg...] the only trustworthy measure. For each guard it
//	                         deletes the guard in a COPY of the tree and runs
//	                         the package's tests. "survived" means the suite
//	                         did not notice, i.e. the guard is unprotected.
//
// mutate edits the file in place and restores it from the bytes it read, in a
// defer, so a failing test run cannot leave the tree mutated. It still touches
// the working tree, so point it at a checkout nobody else is editing. It is
// slow by nature (one test run per guard), which is why it takes package
// arguments: use `list` to pick a package, then `mutate` that one package.
//
// Examples:
//
//	nilguard list ./internal/remotecontrol/cascades
//	nilguard mutate ./internal/remotecontrol/cascades
//	nilguard list        # the whole tree
package main

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strings"
)

func usage() {
	fmt.Print(`nilguard — find nil-receiver guards that no test protects

Usage:
  nilguard list   [packages...]   enumerate guards (static, lower bound)
  nilguard inconsistent [packages...]
                                  find receiver types that guard most methods
                                  but not all: a forgotten guard
  nilguard mutate [packages...]   delete each guard in turn and run that
                                  package's tests; report survivors
  nilguard version

Options (inconsistent):
  -json    machine-readable output
  -min N   how many guarded methods make the convention (default 2)

Options (list):
  -json    machine-readable output
  -only    print only the unprotected candidates

Options (mutate):
  -json    machine-readable output
  -timeout seconds per test run (default 180)

Packages are go package patterns relative to the module root, e.g.
./internal/remotecontrol/cascades. With no argument both commands cover the
whole module.
`)
}

func main() {
	if len(os.Args) < 2 {
		usage()
		os.Exit(1)
	}
	switch os.Args[1] {
	case "version":
		fmt.Println("nilguard 1.0.0 (nil-receiver guard audit)")
	case "inconsistent":
		asJSON, _, _ := parseFlags(os.Args[2:], map[string]bool{"json": true, "min": true})
		minGuarded := 2
		for i, a := range os.Args[2:] {
			if strings.TrimLeft(a, "-") == "min" && i+1 < len(os.Args[2:]) {
				_, _ = fmt.Sscanf(os.Args[2:][i+1], "%d", &minGuarded)
			}
		}
		runInconsistent(positional(os.Args[2:], map[string]bool{"json": true, "min": true}), asJSON, minGuarded)

	case "list":
		asJSON, only, rest := parseFlags(os.Args[2:], map[string]bool{"json": true, "only": true})
		runList(rest, asJSON, only)
	case "mutate":
		timeout := 180
		asJSON := false
		for i, a := range os.Args[2:] {
			switch strings.TrimLeft(a, "-") {
			case "json":
				asJSON = true
			case "timeout":
				if i+1 < len(os.Args[2:]) {
					_, _ = fmt.Sscanf(os.Args[2:][i+1], "%d", &timeout)
				}
			}
		}
		runMutate(positional(os.Args[2:], map[string]bool{"json": true, "timeout": true}), asJSON, timeout)
	default:
		usage()
		os.Exit(1)
	}
}

// entry is one guard.
type entry struct {
	File   string `json:"file"`
	Line   int    `json:"line"`
	Recv   string `json:"recv"`
	Method string `json:"method"`
	// Unprotected is set by `list` from the static scan: no `(*T)(nil)` or
	// `var x *T` appears in the package's tests.
	Unprotected bool `json:"unprotected,omitempty"`
	// Survived is set by `mutate`: deleting the guard left the tests green.
	Survived bool `json:"survived,omitempty"`
	// Killed is set by `mutate`: the tests noticed.
	Killed bool `json:"killed,omitempty"`
	// Detail carries the failing test's message when it was killed.
	Detail string `json:"detail,omitempty"`
}

func moduleRoot() string {
	out, err := exec.Command("go", "env", "GOMOD").Output()
	if err != nil {
		fmt.Fprintln(os.Stderr, "nilguard: go env GOMOD:", err)
		os.Exit(1)
	}
	gomod := strings.TrimSpace(string(out))
	if gomod == "" || gomod == os.DevNull {
		fmt.Fprintln(os.Stderr, "nilguard: not inside a Go module")
		os.Exit(1)
	}
	return filepath.Dir(gomod)
}

// filesFor expands package patterns into the .go files they contain.
func filesFor(root string, pkgs []string, includeTests bool) ([]string, error) {
	args := append([]string{"list", "-f", "{{.Dir}}"}, pkgs...)
	cmd := exec.Command("go", args...)
	cmd.Dir = root
	out, err := cmd.Output()
	if err != nil {
		return nil, fmt.Errorf("go list: %w", err)
	}
	seen := map[string]bool{}
	var files []string
	for _, dir := range strings.Split(strings.TrimSpace(string(out)), "\n") {
		dir = strings.TrimSpace(dir)
		if dir == "" || seen[dir] {
			continue
		}
		seen[dir] = true
		entries, err := os.ReadDir(dir)
		if err != nil {
			continue
		}
		for _, e := range entries {
			if e.IsDir() || !strings.HasSuffix(e.Name(), ".go") {
				continue
			}
			isTest := strings.HasSuffix(e.Name(), "_test.go")
			if isTest != includeTests {
				continue
			}
			files = append(files, filepath.Join(dir, e.Name()))
		}
	}
	sort.Strings(files)
	return files, nil
}

// parseFlags separates known boolean flags from positional arguments wherever
// they appear.
//
// flag.FlagSet stops at the first non-flag argument, so `list ./pkg -json`
// would treat "-json" as a package name. This tool is used that way in
// practice, so it does the separation itself.
func parseFlags(args []string, bools map[string]bool) (asJSON, only bool, rest []string) {
	for _, a := range args {
		name := strings.TrimLeft(a, "-")
		if !strings.HasPrefix(a, "-") {
			rest = append(rest, a)
			continue
		}
		switch name {
		case "json":
			asJSON = true
		case "only":
			only = true
		default:
			// unknown flag or a flag with a value: keep it out of the package list
		}
	}
	return
}

// positional returns the arguments that are not flags or flag values.
func positional(args []string, valued map[string]bool) []string {
	var out []string
	for i := 0; i < len(args); i++ {
		a := args[i]
		if !strings.HasPrefix(a, "-") {
			out = append(out, a)
			continue
		}
		name := strings.TrimLeft(a, "-")
		if valued[name] && i+1 < len(args) {
			i++ // skip the value
		}
	}
	return out
}
