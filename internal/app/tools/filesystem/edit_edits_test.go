package filesystem

// edit_file's Edits form — the atomic multi-edit the 1.5.23 wire advertises.
//
// 【一手】 the request body states four rules, and each has a test here because
// each one is a way the naive implementation is wrong:
//
//	1. "To change several separate places in the same file, set Edits to a list
//	   of {Target, Replacement} pairs … in one call."
//	2. "Target must exactly match existing file text, including whitespace."
//	3. "If a Target appears multiple times … every occurrence is replaced."
//	4. "Every Target in Edits is located in the file as it is before the call,
//	   so edits must not overlap or build on each other … If any edit fails, no
//	   edits are applied and every failing edit is reported."
//
// Rule 4 is the one with real teeth: applying pairs sequentially would let a
// later edit match text an earlier one created, which the contract forbids and
// which would make the clone accept input the reference rejects.

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// writeTemp drops body into a fresh workspace and returns the absolute path.
func writeTemp(t *testing.T, body string) string {
	t.Helper()
	dir := t.TempDir()
	path := filepath.Join(dir, "f.txt")
	if err := os.WriteFile(path, []byte(body), 0o644); err != nil {
		t.Fatalf("write fixture: %v", err)
	}
	return path
}

// runEdit invokes edit_file with the given raw arguments.
func runEdit(t *testing.T, workspace, args string) string {
	t.Helper()
	tool := &EditFile{Workspace: workspace}
	res, err := tool.Run(context.Background(), json.RawMessage(args))
	if err != nil {
		t.Fatalf("Run: %v", err)
	}
	s, ok := res.(string)
	if !ok {
		t.Fatalf("Run returned %T, want string", res)
	}
	return s
}

func TestEditFile_EditsAppliesEveryPairInOneCall(t *testing.T) {
	const before = "alpha one\nbeta two\ngamma three\n"
	path := writeTemp(t, before)
	workspace := filepath.Dir(path)

	res := runEdit(t, workspace, `{"path":"`+path+`","edits":[`+
		`{"target":"alpha one","replacement":"ALPHA"},`+
		`{"target":"gamma three","replacement":"GAMMA"}]}`)

	if strings.Contains(res, "Encountered error") {
		t.Fatalf("edit failed: %s", res)
	}
	if !strings.Contains(res, "Made 2 replacements") {
		t.Errorf("result does not report two replacements: %s", res)
	}
	got, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("read back: %v", err)
	}
	const want = "ALPHA\nbeta two\nGAMMA\n"
	if string(got) != want {
		t.Errorf("file after edits:\n got %q\nwant %q", got, want)
	}
}

// TestEditFile_EditsIsAllOrNothing is rule 4's first half: one bad Target must
// leave the file untouched, not partially edited.
func TestEditFile_EditsIsAllOrNothing(t *testing.T) {
	const before = "alpha one\nbeta two\n"
	path := writeTemp(t, before)
	workspace := filepath.Dir(path)

	res := runEdit(t, workspace, `{"path":"`+path+`","edits":[`+
		`{"target":"alpha one","replacement":"ALPHA"},`+
		`{"target":"NOT IN THE FILE","replacement":"X"}]}`)

	if !strings.Contains(res, "Encountered error") {
		t.Fatalf("expected a failure, got %q", res)
	}
	if !strings.Contains(res, "target content not found") {
		t.Errorf("the failure does not name the cause: %s", res)
	}
	got, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("read back: %v", err)
	}
	if string(got) != before {
		t.Errorf("a failed batch edited the file anyway:\n got %q\nwant %q", got, before)
	}
}

// TestEditFile_EditsReportsEveryFailure is rule 4's second half: the message
// must name all the bad edits, not stop at the first.
func TestEditFile_EditsReportsEveryFailure(t *testing.T) {
	path := writeTemp(t, "alpha one\n")
	res := runEdit(t, filepath.Dir(path), `{"path":"`+path+`","edits":[`+
		`{"target":"MISSING ONE","replacement":"x"},`+
		`{"target":"MISSING TWO","replacement":"y"}]}`)

	if !strings.Contains(res, "MISSING ONE") && !strings.Contains(res, "edit 0") {
		t.Errorf("the first failure is not reported: %s", res)
	}
	if !strings.Contains(res, "edit 1") {
		t.Errorf("the second failure is not reported: %s", res)
	}
}

// TestEditFile_EditsRejectsOverlap pins the "must not overlap" clause. Without
// the check the splice below would silently drop or duplicate text.
func TestEditFile_EditsRejectsOverlap(t *testing.T) {
	const before = "abcdef\n"
	path := writeTemp(t, before)

	res := runEdit(t, filepath.Dir(path), `{"path":"`+path+`","edits":[`+
		`{"target":"abcd","replacement":"X"},`+
		`{"target":"cdef","replacement":"Y"}]}`)

	if !strings.Contains(res, "overlap") {
		t.Fatalf("expected an overlap rejection, got %q", res)
	}
	got, _ := os.ReadFile(path)
	if string(got) != before {
		t.Errorf("an overlapping batch edited the file: %q", got)
	}
}

// TestEditFile_EditsDoesNotBuildOnItself pins the "before the call" half.
// Pair 2's Target is created by pair 1's Replacement; the contract says that
// must NOT match, because every Target is located in the original text.
func TestEditFile_EditsDoesNotBuildOnItself(t *testing.T) {
	const before = "car\n"
	path := writeTemp(t, before)

	res := runEdit(t, filepath.Dir(path), `{"path":"`+path+`","edits":[`+
		`{"target":"car","replacement":"beetle"},`+
		`{"target":"beetle","replacement":"bike"}]}`)

	if !strings.Contains(res, "Encountered error") {
		t.Fatalf("the second edit matched text the first one created; want a failure, got %q", res)
	}
	got, _ := os.ReadFile(path)
	if string(got) != before {
		t.Errorf("the file changed anyway: %q", got)
	}
}

// TestEditFile_EditsReplacesEveryOccurrence is rule 3.
func TestEditFile_EditsReplacesEveryOccurrence(t *testing.T) {
	path := writeTemp(t, "dup dup dup\n")
	res := runEdit(t, filepath.Dir(path), `{"path":"`+path+`","edits":[`+
		`{"target":"dup","replacement":"one"}]}`)

	if strings.Contains(res, "Encountered error") {
		t.Fatalf("edit failed: %s", res)
	}
	got, _ := os.ReadFile(path)
	if string(got) != "one one one\n" {
		t.Errorf("every occurrence was not replaced: %q", got)
	}
}

// TestEditFile_EditsAndSingleEditAreMutuallyExclusive pins the "instead of"
// wording: a call that sets both forms is a caller error, not a merge order.
func TestEditFile_EditsAndSingleEditAreMutuallyExclusive(t *testing.T) {
	path := writeTemp(t, "alpha\n")
	tool := &EditFile{Workspace: filepath.Dir(path)}
	args := `{"path":"` + path + `","target":"alpha","replacement":"X",` +
		`"edits":[{"target":"alpha","replacement":"Y"}]}`
	if _, err := tool.Run(context.Background(), json.RawMessage(args)); err == nil {
		t.Fatal("expected an error when both forms are set")
	}
}

// TestEditFile_SingleEditPathUnchanged guards the old behaviour while the new
// one is added: the single-edit result text is what result_text_test.go pins.
func TestEditFile_SingleEditPathUnchanged(t *testing.T) {
	path := writeTemp(t, "alpha one\nbeta\n")
	res := runEdit(t, filepath.Dir(path), `{"path":"`+path+`","target":"alpha one","replacement":"ALPHA"}`)
	if !strings.Contains(res, "Made 1 replacement") {
		t.Errorf("single-edit result text changed: %s", res)
	}
	if !strings.Contains(res, "starting at line 1") {
		t.Errorf("single-edit line report changed: %s", res)
	}
	got, _ := os.ReadFile(path)
	if string(got) != "ALPHA\nbeta\n" {
		t.Errorf("single edit produced %q", got)
	}
}
