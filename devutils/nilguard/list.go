package main

import (
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strings"
	"time"
)

// runList is the static pass: enumerate every leading nil guard and mark the
// ones whose package has no test that ever builds a nil receiver.
//
// The mark is a lower bound and the output says so. Use it to pick a package,
// then run `mutate` on that package for the real answer.
func runList(pkgs []string, asJSON, only bool) {
	root := moduleRoot()
	if len(pkgs) == 0 {
		pkgs = []string{"./..."}
	}
	prodFiles, err := filesFor(root, pkgs, false)
	if err != nil {
		fmt.Fprintln(os.Stderr, "nilguard:", err)
		os.Exit(1)
	}
	testFiles, err := filesFor(root, pkgs, true)
	if err != nil {
		fmt.Fprintln(os.Stderr, "nilguard:", err)
		os.Exit(1)
	}

	testsByDir := map[string][]string{}
	for _, f := range testFiles {
		d := filepath.Dir(f)
		testsByDir[d] = append(testsByDir[d], f)
	}

	var all []entry
	for _, f := range prodFiles {
		guards, err := scanGuards(f)
		if err != nil {
			continue
		}
		for _, g := range guards {
			g.Unprotected = !testsConstructNil(testsByDir[filepath.Dir(f)], g.Recv)
			all = append(all, g.entry)
		}
	}
	sort.Slice(all, func(i, j int) bool {
		if all[i].File != all[j].File {
			return all[i].File < all[j].File
		}
		return all[i].Line < all[j].Line
	})

	if asJSON {
		enc := json.NewEncoder(os.Stdout)
		enc.SetIndent("", " ")
		_ = enc.Encode(all)
		return
	}

	unprotected := 0
	for _, e := range all {
		if e.Unprotected {
			unprotected++
		}
	}
	fmt.Printf("nil-receiver guards: %d\n", len(all))
	fmt.Printf("  package has a test that builds a nil receiver: %d\n", len(all)-unprotected)
	fmt.Printf("  no such test (candidates):                    %d\n", unprotected)
	if only {
		fmt.Println()
	}
	for _, e := range all {
		if only && !e.Unprotected {
			continue
		}
		mark := " "
		if e.Unprotected {
			mark = "?"
		}
		fmt.Printf("%s %s:%d  %s.%s\n", mark, rel(root, e.File), e.Line, e.Recv, e.Method)
	}
	fmt.Fprintf(os.Stderr,
		"\n'?' is a lower bound on the gap: a test can build a nil receiver through a\n"+
			"variable the scan does not see. `nilguard mutate <pkg>` gives the real answer.\n")
}

func rel(root, p string) string {
	r, err := filepath.Rel(root, p)
	if err != nil {
		return p
	}
	return r
}

// runMutate is the trustworthy pass: for each guard, remove it and run the
// package's tests.
//
// The file is restored from the bytes read before the mutation, in a defer, so
// a panicking test run cannot leave the tree mutated. It still edits the
// working tree in place, so point it at a checkout nobody else is editing.
func runMutate(pkgs []string, asJSON bool, timeoutSec int) {
	root := moduleRoot()
	if len(pkgs) == 0 {
		fmt.Fprintln(os.Stderr, "nilguard: mutate needs at least one package pattern,")
		fmt.Fprintln(os.Stderr, "          e.g. nilguard mutate ./internal/remotecontrol/cascades")
		fmt.Fprintln(os.Stderr, "          (the whole tree takes hours: one test run per guard)")
		os.Exit(1)
	}
	prodFiles, err := filesFor(root, pkgs, false)
	if err != nil {
		fmt.Fprintln(os.Stderr, "nilguard:", err)
		os.Exit(1)
	}

	var all []entry
	for _, f := range prodFiles {
		guards, err := scanGuards(f)
		if err != nil {
			continue
		}
		for _, g := range guards {
			mutated := g.Src[:g.Start] + g.Src[g.End:]
			var res testResult
			func() {
				defer func() { _ = os.WriteFile(f, []byte(g.Src), 0o644) }()
				if err := os.WriteFile(f, []byte(mutated), 0o644); err != nil {
					res = testResult{detail: "WRITE FAILED"}
					return
				}
				pkg := "./" + rel(root, filepath.Dir(f))
				res = runGoTest(pkg, timeoutSec)
			}()
			e := g.entry
			e.Killed = res.killed
			e.Survived = !res.killed && res.detail != "TIMEOUT" && res.detail != "WRITE FAILED"
			e.Detail = res.detail
			all = append(all, e)
			if !asJSON {
				status := "SURVIVED"
				if res.killed {
					status = "killed"
				}
				fmt.Printf("%-8s %s:%d  %s.%s\n", status, rel(root, e.File), e.Line, e.Recv, e.Method)
			}
		}
	}

	survived := 0
	for _, e := range all {
		if e.Survived {
			survived++
		}
	}

	if asJSON {
		enc := json.NewEncoder(os.Stdout)
		enc.SetIndent("", " ")
		_ = enc.Encode(all)
		return
	}
	fmt.Printf("\nchecked %d guards: %d killed, %d survived\n", len(all), len(all)-survived, survived)
	if survived > 0 {
		fmt.Fprintf(os.Stderr,
			"\nA survivor means the guard's rule is held by nothing but a comment.\n"+
				"Either give it a test, or drop the guard and the sentence that justifies it.\n")
	}
}

type testResult struct {
	killed bool
	detail string
}

func runGoTest(pkg string, timeoutSec int) testResult {
	cmd := exec.Command("go", "test", pkg, "-count=1")
	done := make(chan struct{})
	var out []byte
	var runErr error
	go func() {
		out, runErr = cmd.CombinedOutput()
		close(done)
	}()
	select {
	case <-done:
	case <-time.After(time.Duration(timeoutSec) * time.Second):
		if cmd.Process != nil {
			_ = cmd.Process.Kill()
		}
		return testResult{detail: "TIMEOUT"}
	}
	s := string(out)
	if runErr != nil && strings.Contains(s, "[no test files]") {
		return testResult{detail: "NO TESTS"}
	}
	if runErr != nil {
		return testResult{killed: true, detail: firstFailure(s)}
	}
	return testResult{}
}

func firstFailure(s string) string {
	for _, line := range strings.Split(s, "\n") {
		t := strings.TrimSpace(line)
		if strings.HasPrefix(t, "--- FAIL") || strings.Contains(t, "panic:") {
			return t
		}
	}
	return ""
}
