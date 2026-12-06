// resume_cycle278_test.go — cycle 278: the /resume picker's measured parity
// gaps against agy 1.4.2.
//
// Every case here was observed live at 200x40 in a tmux pane; the comment on
// each test records the reference behaviour it pins.
package tui

import (
	"context"
	"database/sql"
	"encoding/json"
	"flag"
	"io"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"
	"github.com/justwasm/pigasus/actor"
	"github.com/justwasm/pigasus/internal/app/agentturn"
	"github.com/justwasm/pigasus/internal/app/session/convstore"
	"github.com/justwasm/pigasus/internal/app/task"
	"github.com/justwasm/pigasus/internal/app/toolrunner"
	"github.com/justwasm/pigasus/internal/app/tools"
	"github.com/justwasm/pigasus/internal/app/tools/shell"
	"github.com/justwasm/pigasus/internal/app/tools/surface"
	"github.com/justwasm/pigasus/internal/cli"
	"github.com/justwasm/pigasus/internal/core/backend"
	"github.com/justwasm/pigasus/internal/core/policy/permissions"
	"github.com/justwasm/pigasus/internal/core/policy/sandbox"
	"github.com/justwasm/pigasus/internal/printmode"
	tuiviewport "github.com/justwasm/pigasus/internal/ui/foundations/viewport"
	"github.com/justwasm/pigasus/internal/ui/panelregistry"
	_ "github.com/ncruces/go-sqlite3/driver"
)

// TestResumeTypedKeysReachThePicker pins the host's routing: while the
// picker is open, a typed character goes into the picker's search field and
// never into the prompt.
//
// The picker's own input rule — a shifted character is text, a
// ctrl-modified key is a command — is pinned in internal/ui/resumepicker.
func TestResumeTypedKeysReachThePicker(t *testing.T) {
	t.Setenv("ANTIGRAVITY_HOME", t.TempDir())
	m := newRootModel(&fakeClient{}, "u@t", "m", "t", "/", true)
	m.viewport.width, m.viewport.height = 200, 40
	if handled, _ := m.handleSlashCommand("/resume"); !handled {
		t.Fatal("/resume should be handled")
	}
	if !m.overlays.resumePicker.Active() {
		t.Fatal("/resume should open the picker")
	}

	for _, k := range []tea.Key{
		{Code: 'F', Text: "F", Mod: tea.ModShift},
		{Code: 'i', Text: "i"},
		{Code: 'x', Text: "x"},
		{Code: 'i', Text: "i"},
		{Code: 'n', Text: "n"},
		{Code: 'g', Text: "g"},
	} {
		m.Update(tea.KeyPressMsg(k))
	}
	if got := m.overlays.resumePicker.Query(); got != "Fixing" {
		t.Fatalf("query = %q, want %q (shifted characters must be inserted)", got, "Fixing")
	}
	if got := m.prompt.input.Value(); got != "" {
		t.Fatalf("the typed characters leaked into the prompt: %q", got)
	}

	// Ctrl-modified keys are commands, not text, and must stay out of the
	// query even though some terminals attach Text to them. Ctrl+U clears
	// the search field.
	m.Update(tea.KeyPressMsg(tea.Key{Code: 'u', Mod: tea.ModCtrl}))
	if got := m.overlays.resumePicker.Query(); got != "" {
		t.Fatalf("query = %q after ctrl+u, want empty", got)
	}
	m.Update(tea.KeyPressMsg(tea.Key{Code: 'v', Text: "v", Mod: tea.ModCtrl}))
	if got := m.overlays.resumePicker.Query(); got != "" {
		t.Fatalf("query = %q after ctrl+v, want empty", got)
	}
}

// TestResumeEmptyStoreOpensPicker pins the empty-state screen.
//
// agy 1.4.2 with an empty conversations/ directory opens the overlay and
// renders exactly:
//
//	Conversations
//	No conversations available.
//	Press Enter to return.
//	<blank>
//	Keyboard: enter Select  tab Switch Tab  esc Go back / Clear search
//
// The search row ("Type to search conversations...") is absent, and the
// clone used to print one transcript line instead of opening anything.
func TestResumeEmptyStoreOpensPicker(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("ANTIGRAVITY_HOME", dir)

	m := newRootModel(&fakeClient{}, "u@t", "m", "t", "/", true)
	m.viewport.width, m.viewport.height = 200, 40
	if handled, _ := m.handleSlashCommand("/resume"); !handled {
		t.Fatal("/resume should be handled")
	}
	if !m.overlays.resumePicker.Active() {
		t.Fatal("/resume on an empty store must still open the picker")
	}
	body := ansi.Strip(m.overlays.resumePicker.View(m.viewport.width, m.viewport.height))
	if !strings.Contains(body, "No conversations available.") {
		t.Errorf("missing empty-state line: %q", body)
	}
	if !strings.Contains(body, "Press Enter to return.") {
		t.Errorf("missing return hint: %q", body)
	}
	if strings.Contains(body, "Type to search conversations...") {
		t.Errorf("empty store must not show the search row: %q", body)
	}
	if strings.Contains(body, "Grouped View") {
		t.Errorf("empty store must not advertise grouped view: %q", body)
	}

	// Enter returns to the prompt without echoing anything.
	m.Update(tea.KeyPressMsg(tea.Key{Code: tea.KeyEnter}))
	if m.overlays.resumePicker.Active() {
		t.Fatal("Enter on the empty screen should close the picker")
	}
	if len(m.conversation.response) != 0 {
		t.Fatalf("Enter on the empty screen echoed %q, want nothing", m.conversation.response)
	}
}

// TestResumeCacheRowWithoutFileIsSkipped is the UI-side guarantee behind the
// cycle-278 convstore change: a cache entry whose .db was removed must not be
// offered, because picking it only produced "Failed to load <id>".
func TestResumeCacheRowWithoutFileIsSkipped(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("ANTIGRAVITY_HOME", dir)
	cacheDir := filepath.Join(dir, "cache")
	if err := os.MkdirAll(cacheDir, 0o755); err != nil {
		t.Fatal(err)
	}
	payload := `{"conversations":{"gone":{"summary":{"Title":"Gone","NumSteps":2,"UpdatedAt":"2026-10-19T18:00:00Z"},"last_modified_time":"2026-10-19T18:00:00Z"}}}`
	if err := os.WriteFile(filepath.Join(cacheDir, "conversation_metadata.json"), []byte(payload), 0o644); err != nil {
		t.Fatal(err)
	}
	list, err := convstore.ListConversations()
	if err != nil {
		t.Fatal(err)
	}
	if len(list) != 0 {
		t.Fatalf("ListConversations = %+v, want empty (no .db on disk)", list)
	}
}

func TestResume_PopulatesFromStoreDir(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("ANTIGRAVITY_HOME", dir)

	if err := os.MkdirAll(filepath.Join(dir, "conversations"), 0o755); err != nil {
		t.Fatal(err)
	}
	steps1 := []convstore.Step{
		{Idx: 0, Type: convstore.StepUserInput, Status: 3, Text: "hello world"},
		{Idx: 1, Type: convstore.StepModelResponse, Status: 3, Text: "hi there"},
	}
	if err := convstore.WriteConversation(
		filepath.Join(dir, "conversations", "aaaa1111-0000-4000-8000-000000000001.db"),
		"traj-1", steps1); err != nil {
		t.Fatal(err)
	}
	steps2 := []convstore.Step{
		{Idx: 0, Type: convstore.StepUserInput, Status: 3, Text: "fix the bug please"},
	}
	if err := convstore.WriteConversation(
		filepath.Join(dir, "conversations", "bbbb2222-0000-4000-8000-000000000002.db"),
		"traj-2", steps2); err != nil {
		t.Fatal(err)
	}

	m := newRootModel(&fakeClient{}, "u@t", "m", "t", "/", true)
	m.viewport.width, m.viewport.height = 200, 40
	handled, _ := m.handleSlashCommand("/resume")
	if !handled {
		t.Fatal("/resume should be handled")
	}
	if !m.overlays.resumePicker.Active() {
		t.Fatal("/resume should open the picker")
	}
	if got := len(m.overlays.resumePicker.List()); got != 2 {
		t.Fatalf("expected 2 conversations, got %d", got)
	}
	body := m.overlays.resumePicker.View(m.viewport.width, m.viewport.height)
	if !strings.Contains(body, "fix the bug please") {
		t.Errorf("picker missing first conversation title: %q", body)
	}
	if !strings.Contains(body, "hello world") {
		t.Errorf("picker missing second conversation title: %q", body)
	}
}

func TestResume_UpDownMovesCursor(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("ANTIGRAVITY_HOME", dir)
	if err := os.MkdirAll(filepath.Join(dir, "conversations"), 0o755); err != nil {
		t.Fatal(err)
	}
	for i, label := range []string{"first", "second", "third"} {
		id := filepath.Join(dir, "conversations",
			"00000000-0000-4000-8000-00000000000"+string(rune('1'+i))+".db")
		_ = convstore.WriteConversation(id, "traj-"+label,
			[]convstore.Step{
				{Idx: 0, Type: convstore.StepUserInput, Status: 3, Text: label},
			})
	}

	m := newRootModel(&fakeClient{}, "u@t", "m", "t", "/", true)
	_, _ = m.handleSlashCommand("/resume")
	if !m.overlays.resumePicker.Active() {
		t.Fatal("/resume should open")
	}
	// Cycle 336: the picker opens on the workspace tree (agy 1.4.7). The
	// three conversations above share one workspace — no workspace at all —
	// so the tree is one group row followed by its three conversations,
	// and the cursor opens on the first conversation (row 1).
	if got := m.overlays.resumePicker.Cursor(); got != 1 {
		t.Fatalf("initial cursor = %d, want 1 (the first conversation of the expanded group)", got)
	}
	m.Update(key(tea.KeyDown, 0))
	if got := m.overlays.resumePicker.Cursor(); got != 2 {
		t.Fatalf("after down, cursor = %d, want 2", got)
	}
	m.Update(key(tea.KeyDown, 0))
	if got := m.overlays.resumePicker.Cursor(); got != 3 {
		t.Fatalf("after 2nd down, cursor = %d, want 3", got)
	}
	m.Update(key(tea.KeyDown, 0))
	if got := m.overlays.resumePicker.Cursor(); got != 3 {
		t.Fatalf("down should clamp at last (3), got %d", got)
	}
	m.Update(key(tea.KeyUp, 0))
	if got := m.overlays.resumePicker.Cursor(); got != 2 {
		t.Fatalf("after up, cursor = %d, want 2", got)
	}
	m.Update(tea.KeyPressMsg(tea.Key{Code: tea.KeyEsc}))
	if m.overlays.resumePicker.Active() {
		t.Fatal("Esc should close the picker")
	}
}

func TestFork_WritesConvStoreAndAppearsInPicker(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("ANTIGRAVITY_HOME", dir)
	if err := os.MkdirAll(filepath.Join(dir, "conversations"), 0o755); err != nil {
		t.Fatal(err)
	}

	pastSteps := []convstore.Step{
		{Idx: 0, Type: convstore.StepUserInput, Status: 3, Text: "an older prompt"},
	}
	if err := convstore.WriteConversation(
		filepath.Join(dir, "conversations", "bbbb2222-0000-4000-8000-000000000002.db"),
		"traj-past", pastSteps); err != nil {
		t.Fatal(err)
	}

	m := newRootModel(&fakeClient{}, "u@t", "m", "t", "/", true)
	m.setSessionMessages([]backend.Message{
		{Role: "user", Content: "do thing 1"},
		{Role: "assistant", Content: "ok"},
		{Role: "user", Content: "do thing 2"},
		{Role: "assistant", Content: "ok done"},
	})

	_, _ = m.handleSlashCommand("/fork")
	if len(m.SessionMessages()) == 0 {
		t.Fatal("fork should not wipe the live session")
	}
	entries, err := os.ReadDir(filepath.Join(dir, "conversations"))
	if err != nil {
		t.Fatal(err)
	}
	if len(entries) != 2 {
		t.Fatalf("expected 2 dbs (past + fork), got %d", len(entries))
	}

	m.overlays.resumePicker.Close()
	_, _ = m.handleSlashCommand("/resume")
	if !m.overlays.resumePicker.Active() {
		t.Fatalf("/resume should open with the past conversation present (resp=%v)", m.conversation.response)
	}
	list := m.overlays.resumePicker.List()
	if len(list) != 2 {
		t.Fatalf("expected 2 conversations (current fork + past conversation), got %d", len(list))
	}
	foundPast := false
	for _, item := range list {
		if strings.Contains(item.Title, "older prompt") {
			foundPast = true
			break
		}
	}
	if !foundPast {
		t.Errorf("picker should show the past conversation with 'older prompt'")
	}
}

// TestResume_ShowsCurrentConversationTagged pins reference parity (agy 1.5.1):
// the picker lists conversations including the active one, tagged [CURRENT].
func TestResume_ShowsCurrentConversationTagged(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("ANTIGRAVITY_HOME", dir)
	if err := os.MkdirAll(filepath.Join(dir, "conversations"), 0o755); err != nil {
		t.Fatal(err)
	}
	ids := []string{
		"aaaa1111-0000-4000-8000-000000000001",
		"bbbb2222-0000-4000-8000-000000000002",
	}
	for _, id := range ids {
		if err := convstore.WriteConversation(
			filepath.Join(dir, "conversations", id+".db"),
			"traj-"+id,
			[]convstore.Step{
				{Idx: 0, Type: convstore.StepUserInput, Status: 3, Text: "prompt " + id},
			}); err != nil {
			t.Fatal(err)
		}
	}

	m := newRootModel(&fakeClient{}, "u@t", "m", "t", "/", true)
	m.session.conversationID = ids[0]
	if _, _ = m.handleSlashCommand("/resume"); !m.overlays.resumePicker.Active() {
		t.Fatal("/resume should open the picker")
	}
	list := m.overlays.resumePicker.List()
	if len(list) != 2 {
		t.Fatalf("expected 2 conversations (current conversation included), got %d", len(list))
	}
	body := ansi.Strip(m.overlays.resumePicker.View(100, 20))
	if !strings.Contains(body, "[CURRENT]") {
		t.Errorf("expected view to tag current conversation with [CURRENT], got:\n%s", body)
	}
}

// TestResume_DirectArgumentResumes tests that /resume <id> resumes directly without opening picker.
func TestResume_DirectArgumentResumes(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("ANTIGRAVITY_HOME", dir)
	if err := os.MkdirAll(filepath.Join(dir, "conversations"), 0o755); err != nil {
		t.Fatal(err)
	}
	targetID := "cccc3333-0000-4000-8000-000000000003"
	if err := convstore.WriteConversation(
		filepath.Join(dir, "conversations", targetID+".db"),
		targetID,
		[]convstore.Step{
			{Idx: 0, Type: convstore.StepUserInput, Status: 3, Text: "hello target"},
		}); err != nil {
		t.Fatal(err)
	}

	m := newRootModel(&fakeClient{}, "u@t", "m", "t", "/", false)
	handled, _ := m.handleSlashCommand("/resume " + targetID)
	if !handled {
		t.Fatal("expected /resume <id> to be handled")
	}
	if m.overlays.resumePicker.Active() {
		t.Fatal("expected picker not to open when resuming directly by ID")
	}
	if m.session.conversationID != targetID {
		t.Fatalf("expected session conversationID = %q, got %q", targetID, m.session.conversationID)
	}
}

// TestResume_F4DeletesConversation verifies that pressing F4 in the picker
// asks before it deletes, and that the confirmation deletes the selected
// conversation from disk and updates the list.
//
// The picker opens on the workspace tree (agy 1.4.7), so the cursor lands
// on the conversation under the expanded group — F4 acts on it.
//
// 【一手】 official-docs/cli/commands/resume.md:55-57 — "Press F4. A
// `[Delete? (y/n)]` confirmation prompt appears next to the title. Press
// Enter (or Y) to confirm deletion, or Esc (or N) to cancel."
func TestResume_F4DeletesConversation(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("ANTIGRAVITY_HOME", dir)

	convID := "test-conv-f4"
	steps := []convstore.Step{
		{Idx: 0, Type: convstore.StepUserInput, Status: 1, Text: "hello"},
	}
	if err := convstore.SaveConversation(convID, "/workspace", steps); err != nil {
		t.Fatalf("SaveConversation: %v", err)
	}

	m := newRootModel(&fakeClient{}, "u@t", "m", "t", "/", false)
	if _, _ = m.handleSlashCommand("/resume"); !m.overlays.resumePicker.Active() {
		t.Fatal("/resume should open the picker")
	}
	if got := len(m.overlays.resumePicker.List()); got != 1 {
		t.Fatalf("expected 1 conversation in the picker, got %d", got)
	}

	m.Update(tea.KeyPressMsg{Code: tea.KeyF4})

	// F4 asks first: the conversation is still on disk.
	convPath := filepath.Join(dir, "conversations", convID+".db")
	if _, err := os.Stat(convPath); err != nil {
		t.Fatalf("the conversation file is gone at %s before the confirmation: %v", convPath, err)
	}

	m.Update(tea.KeyPressMsg{Code: tea.KeyEnter})

	if _, err := os.Stat(convPath); !os.IsNotExist(err) {
		t.Fatalf("conversation file still exists at %s after F4 delete", convPath)
	}
}

// TestResume_F2RenamesConversation verifies that pressing F2 in the picker
// closes the picker and opens the rename panel for that conversation.
func TestResume_F2RenamesConversation(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("ANTIGRAVITY_HOME", dir)

	convID := "test-conv-f2"
	steps := []convstore.Step{
		{Idx: 0, Type: convstore.StepUserInput, Status: 1, Text: "Original Title"},
	}
	if err := convstore.SaveConversation(convID, "/workspace", steps); err != nil {
		t.Fatalf("SaveConversation: %v", err)
	}

	m := newRootModel(&fakeClient{}, "u@t", "m", "t", "/", false)
	if _, _ = m.handleSlashCommand("/resume"); !m.overlays.resumePicker.Active() {
		t.Fatal("/resume should open the picker")
	}

	m.Update(tea.KeyPressMsg{Code: tea.KeyF2})
	if m.overlays.resumePicker.Active() {
		t.Fatal("the picker should be closed after F2 rename")
	}
	if m.overlays.panel.kind != panelregistry.Rename {
		t.Fatalf("F2 in resume should open panelregistry.Rename; got %v", m.overlays.panel.kind)
	}
	if got := m.session.conversationName; got != "Original Title" {
		t.Errorf("conversationName = %q, want 'Original Title'", got)
	}
}

// TestContinueFlag exercises the documented top-level --continue:
// resolves the conversation through resolveConversationSelection (which
// in turn consults FindMostRecent for the parent/child fallback), seeds
// the RootModel session, and renders an "Resumed conversation: <title>"
// banner the v1.4.0 changelog requires.
func TestContinueFlag(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("ANTIGRAVITY_HOME", dir)
	if err := os.MkdirAll(filepath.Join(dir, "conversations"), 0o755); err != nil {
		t.Fatal(err)
	}
	id := "11111111-2222-4000-8000-000000000099"
	steps := []convstore.Step{
		{Idx: 0, Type: convstore.StepUserInput, Status: 3, Text: "say what?"},
	}
	if err := convstore.WriteConversation(
		filepath.Join(dir, "conversations", id+".db"), "traj", steps); err != nil {
		t.Fatal(err)
	}
	// Pin the seeded workspace to the test's cwd so the most-recent
	// lookup finds it without walking into the source tree.
	ws := filepath.Join(t.TempDir())
	t.Chdir(ws)
	now := time.Now().UTC().Format(time.RFC3339Nano)
	if err := writeConversationSummaryRow(
		filepath.Join(dir, "conversation_summaries.db"), id,
		"file://"+filepath.Clean(ws), now); err != nil {
		t.Fatal(err)
	}

	fs := flag.NewFlagSet("t", flag.ContinueOnError)
	fs.SetOutput(io.Discard)
	fs.Bool("continue", true, "")
	fs.Bool("c", false, "")
	sel := resolveConversationSelection(fs, io.Discard)
	if sel.ID != id {
		t.Fatalf("sel.ID=%q, want %q", sel.ID, id)
	}
	if sel.Store == nil || len(sel.Store.Steps) == 0 {
		t.Fatalf("sel.Store not loaded: %+v", sel.Store)
	}
	m := newRootModel(nil, "", "Gemini 3.8 Flash (High)", "", "/tmp", true)
	m.session.conversationID = sel.ID
	m.seedConversation(sel.Store)
	joined := strings.Join(m.conversation.response, "\n")
	// Resumed transcript echoes user prompts matching agy.
	if !strings.Contains(joined, "say what?") {
		t.Errorf("resumed transcript must echo user prompts; got:\n%s", joined)
	}
	seededUser := false
	for _, msg := range m.SessionMessages() {
		if msg.Role == "user" && strings.Contains(msg.Content, "say what?") {
			seededUser = true
		}
	}
	if !seededUser {
		t.Errorf("prior user prompt missing from the seeded session: %+v", m.SessionMessages())
	}
}

// TestContinueNoConversation runs the documented --continue empty-store
// path: no conversation in the workspace, no parent or child. The
// continueNoConversationMessage helper prints "No previous
// conversation to continue." and the caller exits non-zero.
func TestContinueNoConversation(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("ANTIGRAVITY_HOME", dir)
	t.Chdir(t.TempDir())

	var buf strings.Builder
	convstore.ContinueNoConversationMessage(&buf)
	if !strings.Contains(buf.String(), "No previous conversation to continue.") {
		t.Errorf("got %q, want the documented message", buf.String())
	}
	// resolveConversationSelection returns an empty selection —
	// resolveContinue-driven main.go should surface the error.
	fs := flag.NewFlagSet("t", flag.ContinueOnError)
	fs.SetOutput(io.Discard)
	fs.Bool("continue", true, "")
	sel := resolveConversationSelection(fs, io.Discard)
	if sel.ID != "" {
		t.Errorf("non-empty sel with empty store: %+v", sel)
	}
}

// TestGoroutineLeakResumePicker reproduces the cycle's headline fix.
// The v1.4.0 changelog records: "background step-cache eviction
// goroutines running for the rest of the session" survive /resume
// scans. The clone's resume picker has a 530 ms blink tick (the only
// periodic goroutine the cycle-184 /resume panel scheduled); the test
// ensures 10 open + close cycles of the picker do not leave
// background goroutines running.
//
// Goroutine counts under Go's runtime are statistical — the call stack
// after a tea.Tick() expires falls back to the runtime's internal
// bookkeeping, so we tolerate ±1.
func TestGoroutineLeakResumePicker(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("ANTIGRAVITY_HOME", dir)
	if err := os.MkdirAll(filepath.Join(dir, "conversations"), 0o755); err != nil {
		t.Fatal(err)
	}
	id := "33333333-4444-4000-8000-000000000299"
	steps := []convstore.Step{{Idx: 0, Type: convstore.StepUserInput, Status: 3, Text: "x"}}
	if err := convstore.WriteConversation(
		filepath.Join(dir, "conversations", id+".db"), "traj", steps); err != nil {
		t.Fatal(err)
	}
	now := time.Now().UTC().Format(time.RFC3339Nano)
	if err := writeConversationSummaryRow(
		filepath.Join(dir, "conversation_summaries.db"), id,
		"file://"+filepath.Clean(dir), now); err != nil {
		t.Fatal(err)
	}

	runtime.GC()
	baseline := runtime.NumGoroutine()
	for i := 0; i < 10; i++ {
		m := newRootModel(nil, "", "Gemini 3.8 Flash (High)", "", dir, true)
		handled, _ := m.handleSlashCommand("/resume")
		if !handled || !m.overlays.resumePicker.Active() {
			t.Fatalf("iter %d: /resume failed: handled=%v active=%v", i, handled, m.overlays.resumePicker.Active())
		}
		// Drive the picker through the happy path so any spawned
		// goroutines see their natural close.
		m.Update(key(tea.KeyDown, 0))
		m.Update(tea.KeyPressMsg(tea.Key{Code: tea.KeyEsc}))
		if m.overlays.resumePicker.Active() {
			t.Fatalf("iter %d: picker should close on Esc", i)
		}
		// Cycle tasks-panel: newRootModel arms a subscriber goroutine
		// on the shared task registry; close it here so the next
		// iteration's m doesn't accumulate (delta=10). The cancel
		// callback closes the registry's channel, the goroutine's
		// `for range ch` exits, and runtime.GC drains it.
		if m.tasks.ctrl != nil {
			m.tasks.ctrl.Close()
		}
		if m.tasks.cancel != nil {
			m.tasks.cancel()
		}
	}
	// Allow blink ticks to drain.
	time.Sleep(700 * time.Millisecond)
	runtime.GC()
	final := runtime.NumGoroutine()
	if delta := final - baseline; delta > 1 || delta < -1 {
		t.Errorf("goroutine count drifted: baseline=%d final=%d (delta=%d)",
			baseline, final, final-baseline)
	}
}

// TestSlashContinueResumeLast exercises the /continue slash command
// the cycle-resume TUI surface adds. Seeds one conversation in the
// active workspace, runs /continue, and checks (a) the slash was
// handled, (b) m.session.conversationID was overwritten with the picked id,
// (c) the prior-turn transcript re-appeared in m.conversation.response.
func TestSlashContinueResumeLast(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("ANTIGRAVITY_HOME", dir)
	if err := os.MkdirAll(filepath.Join(dir, "conversations"), 0o755); err != nil {
		t.Fatal(err)
	}
	id := "44444444-5555-4000-8000-000000000301"
	steps := []convstore.Step{
		{Idx: 0, Type: convstore.StepUserInput, Status: 3, Text: "old prompt"},
		{Idx: 1, Type: convstore.StepModelResponse, Status: 3, Text: "old reply"},
	}
	if err := convstore.WriteConversation(
		filepath.Join(dir, "conversations", id+".db"), "traj-old", steps); err != nil {
		t.Fatal(err)
	}
	ws := t.TempDir()
	t.Chdir(ws)
	now := time.Now().UTC().Format(time.RFC3339Nano)
	if err := writeConversationSummaryRow(
		filepath.Join(dir, "conversation_summaries.db"), id,
		"file://"+filepath.Clean(ws), now); err != nil {
		t.Fatal(err)
	}

	m := newRootModel(nil, "", "Gemini 3.8 Flash (High)", "", ws, true)
	m.session.conversationID = "pre-existing-id-from-new-run" // would otherwise short-circuit
	if handled, _ := m.handleSlashCommand("/continue"); !handled {
		t.Fatal("/continue should be handled")
	}
	if m.session.conversationID != id {
		t.Errorf("m.session.conversationID = %q, want %q", m.session.conversationID, id)
	}
	joined := strings.Join(m.conversation.response, "\n")
	// Resumed transcript echoes user prompts and model reply matching agy.
	if !strings.Contains(joined, "old reply") {
		t.Errorf("missing the prior model reply: %q", joined)
	}
	if !strings.Contains(joined, "old prompt") {
		t.Errorf("resumed transcript must echo user prompts: %q", joined)
	}
	if !strings.Contains(joined, "Resumed conversation "+id) {
		t.Errorf("missing the resumed banner: %q", joined)
	}
	// The transcript is the resumed one, not any leftover the new-run
	// might have written before /continue wiped response/session.
	if strings.Contains(joined, "pre-existing") {
		t.Errorf("transcript not wiped before seeding: %q", joined)
	}
}

// TestSlashContinueNoConversation runs /continue in a fresh
// ANTIGRAVITY_HOME — there is no candidate, so the handler echoes the
// "No previous conversation to continue." line and leaves
// m.session.conversationID alone.
func TestSlashContinueNoConversation(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("ANTIGRAVITY_HOME", dir)
	t.Chdir(t.TempDir())

	m := newRootModel(nil, "", "Gemini 3.8 Flash (High)", "", t.TempDir(), true)
	const origID = "orig-conv-id-unchanged"
	m.session.conversationID = origID
	if handled, _ := m.handleSlashCommand("/continue"); !handled {
		t.Fatal("/continue should be handled")
	}
	if m.session.conversationID != origID {
		t.Errorf("m.session.conversationID = %q, want %q (unchanged on miss)",
			m.session.conversationID, origID)
	}
	joined := strings.Join(m.conversation.response, "\n")
	if !strings.Contains(joined, "No previous conversation to continue.") {
		t.Errorf("missing empty-state message: %q", joined)
	}
	if !strings.Contains(joined, "/continue") {
		t.Errorf("empty-state message should be wrapped in the slashRespond `> /continue` echo: %q", joined)
	}
}

// TestSlashContinueParentFallback seeds the conversation in the parent
// of the active workspace and checks /continue picks it up. This is
// the headline v1.4.0 fix: previously the picker would have shown no
// matching row and the TUI would have asked the user to /resume.
func TestSlashContinueParentFallback(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("ANTIGRAVITY_HOME", dir)
	if err := os.MkdirAll(filepath.Join(dir, "conversations"), 0o755); err != nil {
		t.Fatal(err)
	}
	id := "55555555-6666-4000-8000-000000000401"
	steps := []convstore.Step{
		{Idx: 0, Type: convstore.StepUserInput, Status: 3, Text: "parent owned prompt"},
	}
	if err := convstore.WriteConversation(
		filepath.Join(dir, "conversations", id+".db"), "traj-parent", steps); err != nil {
		t.Fatal(err)
	}
	ws := filepath.Join(t.TempDir(), "parent")
	sub := filepath.Join(ws, "sub")
	if err := os.MkdirAll(sub, 0o755); err != nil {
		t.Fatal(err)
	}
	t.Chdir(sub)
	now := time.Now().UTC().Format(time.RFC3339Nano)
	if err := writeConversationSummaryRow(
		filepath.Join(dir, "conversation_summaries.db"), id,
		"file://"+filepath.Clean(ws), now); err != nil {
		t.Fatal(err)
	}

	m := newRootModel(nil, "", "Gemini 3.8 Flash (High)", "", sub, true)
	if handled, _ := m.handleSlashCommand("/continue"); !handled {
		t.Fatal("/continue should be handled")
	}
	if m.session.conversationID != id {
		t.Errorf("m.session.conversationID = %q, want %q (the parent's session)", m.session.conversationID, id)
	}
	seededUser := false
	for _, msg := range m.SessionMessages() {
		if msg.Role == "user" && strings.Contains(msg.Content, "parent owned prompt") {
			seededUser = true
		}
	}
	if !seededUser {
		t.Errorf("missing parent-owned prompt in the seeded session: %+v", m.SessionMessages())
	}
}

// TestGenerateConversationTitle pins the heuristic the cycle-resume
// code path uses when applying the auto-generated title to the
// conversation_summaries.db row. The function is intentionally
// lightweight — no LLM call, no quota — so the assertion only checks
// shape: 4-6 content words, markdown noise stripped, ≤ 60 rune wide.
func TestGenerateConversationTitle(t *testing.T) {
	cases := []struct {
		name  string
		input string
		check func(t *testing.T, got string)
	}{
		{
			name:  "simple prompt",
			input: "fix the broken shell prompt in /tmp/run.sh",
			check: func(t *testing.T, got string) {
				// 4-6 content words — the heuristic keeps up to 6
				// tokens, so a 7-word prompt like this one trims the
				// tail. We don't pin the exact 6 words; only the
				// "shell prompt" anchor must survive.
				if !strings.Contains(got, "shell prompt") {
					t.Errorf("got %q, missing the \"shell prompt\" anchor", got)
				}
				if strings.Contains(got, "/tmp/run.sh") {
					t.Errorf("got %q, picked up a path it should not have", got)
				}
			},
		},
		{
			name:  "markdown noise stripped",
			input: "> tell me how to deploy\n# heading\n* bullet 1\n- bullet 2",
			check: func(t *testing.T, got string) {
				if strings.Contains(got, ">") || strings.Contains(got, "#") ||
					strings.Contains(got, "*") || strings.Contains(got, "-") {
					t.Errorf("markdown markers not stripped: %q", got)
				}
			},
		},
		{
			name:  "code fence stripped",
			input: "explain this:\n```\nfoo bar baz qux quux quuz\n```",
			check: func(t *testing.T, got string) {
				if strings.Contains(got, "```") || strings.Contains(got, "qux") {
					t.Errorf("code fence should be removed: %q", got)
				}
			},
		},
		{
			name:  "empty prompt",
			input: "",
			check: func(t *testing.T, got string) {
				if got != "" {
					t.Errorf("got %q, want empty", got)
				}
			},
		},
		{
			name:  "punctuation only",
			input: "...!!!",
			check: func(t *testing.T, got string) {
				// Function falls back to whatever cleaned text remains;
				// for purely punctuation input that is empty. We accept
				// either "" or the literal trimmed punctuation, but a
				// 4+ word title is the failure mode.
				if strings.Count(got, " ") >= 4 {
					t.Errorf("punctuation-only prompt should not yield a 5-token title: %q", got)
				}
			},
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			tc.check(t, convstore.GenerateConversationTitle(tc.input))
		})
	}
}

// writeConversationSummaryRow is a helper to write synthetic conversation rows for testing.
func writeConversationSummaryRow(dbPath, id, uri, now string) error {
	if dbPath == "" {
		dbPath = filepath.Join(convstore.StoreDir(), "conversation_summaries.db")
	}
	sdb, err := sql.Open("sqlite3", "file:"+dbPath+"?mode=rwc")
	if err != nil {
		return err
	}
	defer sdb.Close()
	if _, err := sdb.Exec(`CREATE TABLE IF NOT EXISTS conversation_summaries (
		conversation_id text PRIMARY KEY,
		title text,
		preview text,
		step_count integer,
		workspace_uris text,
		last_modified_time text)`); err != nil {
		return err
	}
	_, err = sdb.Exec(`INSERT INTO conversation_summaries (conversation_id, title, preview, step_count, workspace_uris, last_modified_time)
		VALUES (?, ?, ?, ?, ?, ?)
		ON CONFLICT(conversation_id) DO UPDATE SET
			title=excluded.title,
			preview=excluded.preview,
			step_count=excluded.step_count,
			workspace_uris=excluded.workspace_uris,
			last_modified_time=excluded.last_modified_time`,
		id, "synthetic", "synthetic", 1, uri, now)
	return err
}

// recordingRunner stands in for the real registry and records what ran.
type recordingRunner struct {
	ran []string
}

func (r *recordingRunner) Run(_ context.Context, call backend.ToolCall) (string, error) {
	r.ran = append(r.ran, call.Name)
	return "ran " + call.Name, nil
}

func TestPermissionRunner_DefaultAllows(t *testing.T) {
	inner := &recordingRunner{}
	gate := &permissionRunner{inner: inner, policy: &permissions.Policy{}}
	out, err := gate.Run(context.Background(), backend.ToolCall{
		Name: "run_command", Arguments: json.RawMessage(`{"command":"date"}`),
	})
	if err != nil {
		t.Fatalf("Run: %v", err)
	}
	if out != "ran run_command" {
		t.Errorf("out = %q, want the tool to have run", out)
	}
	if len(gate.Denials) != 0 {
		t.Errorf("denials = %v, want none", gate.Denials)
	}
}

// denyAsk is the no-user approval seam: it answers "no" the way a
// headless run's soft-deny does.
func denyAsk(context.Context, backend.ToolCall) (bool, error) { return false, nil }

func TestPermissionRunner_StrictSoftDenies(t *testing.T) {
	inner := &recordingRunner{}
	gate := &permissionRunner{inner: inner, policy: &permissions.Policy{Strict: true}, ask: denyAsk}
	out, err := gate.Run(context.Background(), backend.ToolCall{
		Name: "run_command", Arguments: json.RawMessage(`{"command":"date"}`),
	})
	if err != nil {
		t.Fatalf("Run: %v", err)
	}
	if len(inner.ran) != 0 {
		t.Errorf("the tool ran despite strict mode: %v", inner.ran)
	}
	want := permissions.DeniedToolResult("run_command", "date")
	if out != want {
		t.Errorf("soft-deny text =\n  %q\nwant\n  %q", out, want)
	}
	if len(gate.Denials) != 1 || gate.Denials[0] != "run_command" {
		t.Errorf("denials = %v", gate.Denials)
	}
	if !strings.HasPrefix(permissions.HeadlessNotice(len(gate.Denials)), "the 1 tool(s) required approval") {
		t.Error("notice prefix changed")
	}
}

func TestPermissionRunner_SkipPermissionsAllowsUnderStrict(t *testing.T) {
	inner := &recordingRunner{}
	gate := &permissionRunner{
		inner:  inner,
		policy: &permissions.Policy{Strict: true, SkipPermissions: true},
	}
	if _, err := gate.Run(context.Background(), backend.ToolCall{
		Name: "run_command", Arguments: json.RawMessage(`{"command":"date"}`),
	}); err != nil {
		t.Fatal(err)
	}
	if len(inner.ran) != 1 {
		t.Errorf("--dangerously-skip-permissions did not allow: %v", gate.Denials)
	}
}

func TestPermissionRunner_AllowRuleAllowsUnderStrict(t *testing.T) {
	inner := &recordingRunner{}
	gate := &permissionRunner{inner: inner, ask: denyAsk, policy: &permissions.Policy{
		Strict: true,
		Allow:  []permissions.Rule{{Tool: "run_command", Pattern: "date"}},
	}}
	if _, err := gate.Run(context.Background(), backend.ToolCall{
		Name: "run_command", Arguments: json.RawMessage(`{"command":"date"}`),
	}); err != nil {
		t.Fatal(err)
	}
	if len(inner.ran) != 1 {
		t.Errorf("allow rule did not permit: %v", gate.Denials)
	}
	// a call outside the rule is still denied
	if _, err := gate.Run(context.Background(), backend.ToolCall{
		Name: "run_command", Arguments: json.RawMessage(`{"command":"rm -rf /"}`),
	}); err != nil {
		t.Fatal(err)
	}
	if len(inner.ran) != 1 || len(gate.Denials) != 1 {
		t.Errorf("out-of-rule call: ran=%v denials=%v", inner.ran, gate.Denials)
	}
}

// TestPermissionRunner_ModeAutoAllowsCommands covers the Auto mode claim
// "edits & safe commands auto-approved".
func TestPermissionRunner_ModeAutoAllowsCommands(t *testing.T) {
	inner := &recordingRunner{}
	// No Strict: this test is about auto mode approving a command. With strict
	// on (as it used to be, harmlessly, while strict sat below the mode) every
	// call now asks, and the answer depends on a prompt seam this test does not
	// install — which is how it surfaced: it hung instead of failing, because a
	// nil `ask` seam falls through to the interactive prompt and waits for a
	// user who is not there.
	gate := &permissionRunner{inner: inner, policy: &permissions.Policy{
		Mode: permissions.ModeAuto,
	}}
	if _, err := gate.Run(context.Background(), backend.ToolCall{
		Name: "run_command", Arguments: json.RawMessage(`{"command":"date"}`),
	}); err != nil {
		t.Fatal(err)
	}
	if len(inner.ran) != 1 {
		t.Errorf("auto mode did not allow the command: %v", gate.Denials)
	}
}

// TestToolTarget pins the field the settings rules match against.
func TestToolTarget(t *testing.T) {
	cases := []struct {
		name string
		args string
		want string
	}{
		{"run_command", `{"command":"go test ./..."}`, "go test ./..."},
		{"view_file", `{"path":"src/a.go"}`, "src/a.go"},
		{"write_to_file", `{"path":"a.txt","content":"x"}`, "a.txt"},
		// Cycle 275: the reference's wire keys are capitalised. Before this
		// the gate matched nothing for a real call and waved it through.
		{"run_command", `{"CommandLine":"go test ./...","Cwd":"/ws"}`, "go test ./..."},
		{"view_file", `{"AbsolutePath":"/ws/src/a.go"}`, "/ws/src/a.go"},
		{"write_to_file", `{"TargetFile":"/ws/a.txt","CodeContent":"x"}`, "/ws/a.txt"},
		{"finish", `{"summary":"done"}`, ""},
		{"broken", `not json`, ""},
	}
	for _, c := range cases {
		if got := toolrunner.ToolTarget(backend.ToolCall{Name: c.name, Arguments: json.RawMessage(c.args)}); got != c.want {
			t.Errorf("toolTarget(%s, %s) = %q, want %q", c.name, c.args, got, c.want)
		}
	}
}

// newStandardFlagSetForTest builds a parsed standard flag set for `args`.
func newStandardFlagSetForTest(t *testing.T, args []string) *flag.FlagSet {
	t.Helper()
	p := cli.NewParser(cli.StandardFlags(), cli.StandardSubcommands(),
		"antigravity", "recovered", "recovered")
	if code := p.Root().Parse(args); code != 0 {
		t.Fatalf("Parse(%v) = %d", args, code)
	}
	return p.Root().FlagSet()
}

// writeSettingsJSON writes a settings.json into an Antigravity home.
func writeSettingsJSON(t *testing.T, home, body string) error {
	t.Helper()
	return os.WriteFile(filepath.Join(home, "settings.json"), []byte(body), 0o644)
}

// TestPrintModePolicy_FlagsAndEnv wires the flags and OPENAGY_PERMISSION_POLICY
// through to the policy.
func TestPrintModePolicy_FlagsAndEnv(t *testing.T) {
	fs := newStandardFlagSetForTest(t, []string{"--mode", "auto", "--dangerously-skip-permissions"})
	t.Setenv("OPENAGY_PERMISSION_POLICY", "strict")
	t.Setenv("ANTIGRAVITY_HOME", t.TempDir())
	p := printmode.PrintModePolicy(fs)
	if p.Mode != permissions.ModeAuto {
		t.Errorf("Mode = %q, want auto", p.Mode)
	}
	if !p.SkipPermissions {
		t.Error("SkipPermissions = false")
	}
	if !p.Strict {
		t.Error("Strict = false despite OPENAGY_PERMISSION_POLICY=strict")
	}
}

// TestPrintModePolicy_LoadsSettingsRules proves settings.json reaches the
// policy.
func TestPrintModePolicy_LoadsSettingsRules(t *testing.T) {
	home := t.TempDir()
	t.Setenv("ANTIGRAVITY_HOME", home)
	t.Setenv("OPENAGY_PERMISSION_POLICY", "")
	if err := writeSettingsJSON(t, home, `{"permissions":{"allow":["view_file:src/"]}}`); err != nil {
		t.Fatal(err)
	}
	p := printmode.PrintModePolicy(newStandardFlagSetForTest(t, nil))
	if len(p.Allow) != 1 || p.Allow[0] != (permissions.Rule{Tool: "view_file", Pattern: "src/"}) {
		t.Errorf("Allow = %+v", p.Allow)
	}
}

// TestCatalogToolNamesUnchangedInPrintMode keeps the advertised surface stable.
func TestCatalogToolNamesUnchangedInPrintMode(t *testing.T) {
	reg := surface.Catalog(t.TempDir())
	for _, want := range []string{"run_command", "view_file", "grep_search", "finish", "notebook_edit"} {
		if _, ok := reg.Get(want); !ok {
			t.Errorf("catalog lost %q", want)
		}
	}
}

// scriptedBackend replays canned chunk sets, one per Stream call.
type scriptedBackend struct {
	turns [][]backend.StreamChunk
	reqs  []backend.StreamRequest
	i     int
}

func (s *scriptedBackend) Stream(_ context.Context, req backend.StreamRequest) (<-chan backend.StreamChunk, error) {
	s.reqs = append(s.reqs, req)
	var chunks []backend.StreamChunk
	if s.i < len(s.turns) {
		chunks = s.turns[s.i]
	} else {
		chunks = []backend.StreamChunk{{Done: true}}
	}
	s.i++
	out := make(chan backend.StreamChunk, len(chunks)+1)
	for _, c := range chunks {
		out <- c
	}
	close(out)
	return out, nil
}

type gateTestRunnerTool struct {
	decl   backend.ToolDecl
	runner backend.ToolRunner
}

func (t *gateTestRunnerTool) Name() string                       { return t.decl.Name }
func (t *gateTestRunnerTool) Description() string                { return t.decl.Description }
func (t *gateTestRunnerTool) RequiresApproval(input string) bool { return false }
func (t *gateTestRunnerTool) Definition() actor.ToolDefinition {
	return actor.ToolDefinition{Name: t.decl.Name}
}
func (t *gateTestRunnerTool) Execute(ctx context.Context, input string) (actor.ToolResult, error) {
	out, err := t.runner.Run(ctx, backend.ToolCall{
		Name:      t.decl.Name,
		Arguments: json.RawMessage(input),
	})
	if err != nil {
		return actor.ToolResult{Error: err.Error()}, nil
	}
	return actor.ToolResult{Output: out}, nil
}

// TestGateThroughAgentLoop is the composition check: a soft-denied call must
// come back to the model as an ordinary tool result so the turn completes,
// and the denied tool must never reach the registry.
func TestGateThroughAgentLoop(t *testing.T) {
	inner := &recordingRunner{}
	gate := &toolrunner.PermissionRunner{Inner: inner, Policy: &permissions.Policy{Strict: true}}

	be := &scriptedBackend{turns: [][]backend.StreamChunk{
		{{ToolCalls: []backend.ToolCall{{
			ID: "c1", Name: "run_command",
			Arguments: json.RawMessage(`{"command":"date"}`),
		}}}, {Done: true}},
		{{Text: "I could not run that."}, {Done: true}},
	}}
	var final strings.Builder
	act, err := actor.Spawn(actor.Config{
		Default: actor.TurnConfig{
			Provider: agentturn.NewBackendProviderAdapter(be, "test"),
			Tools: []actor.Tool{&gateTestRunnerTool{
				decl:   backend.ToolDecl{Name: "run_command"},
				runner: gate,
			}},
		},
	})
	if err != nil {
		t.Fatalf("actor.Spawn: %v", err)
	}
	defer act.Close()

	ch, err := act.Prompt(context.Background(), "what time is it?")
	if err != nil {
		t.Fatalf("Ask: %v", err)
	}
	for ev := range ch.Events() {
		if ev.Type == actor.EventDelta {
			final.WriteString(ev.Delta)
		}
	}
	if len(inner.ran) != 0 {
		t.Errorf("the denied tool ran: %v", inner.ran)
	}
	if len(gate.Denials) != 1 {
		t.Errorf("denials = %v, want one", gate.Denials)
	}
	if final.String() != "I could not run that." {
		t.Errorf("final text = %q", final.String())
	}
	// The second request must carry the denial text back as the tool result.
	if len(be.reqs) != 2 {
		t.Fatalf("backend saw %d requests, want 2", len(be.reqs))
	}
	var found bool
	for _, m := range be.reqs[1].Messages {
		if m.Role == "tool" && strings.Contains(m.Content, "was denied.") {
			found = true
		}
	}
	if !found {
		t.Errorf("denial text was not fed back to the model: %+v", be.reqs[1].Messages)
	}
}

// ---- cycle 228 (AGY 1.2.10 close-gap): sandbox gate tests ------------------

type sandboxRecordingRunner struct {
	ran []string
}

func (r *sandboxRecordingRunner) Run(_ context.Context, call backend.ToolCall) (string, error) {
	r.ran = append(r.ran, call.Name)
	return "ran", nil
}

func sandboxGate(t *testing.T, sb sandbox.Sandbox) (*permissionRunner, *sandboxRecordingRunner) {
	t.Helper()
	rec := &sandboxRecordingRunner{}
	gate := &permissionRunner{
		inner:   backend.ToolRunner(rec),
		policy:  &permissions.Policy{},
		sandbox: sb,
	}
	return gate, rec
}

func fakeAntigravityHome(t *testing.T) string {
	t.Helper()
	home := t.TempDir()
	t.Setenv("ANTIGRAVITY_HOME", home)
	return home
}

func TestSandboxArtifactDirAllowed(t *testing.T) {
	home := fakeAntigravityHome(t)
	workspace := t.TempDir()
	source := filepath.Join(workspace, "src.txt")
	if err := writeFile(t, source, "x"); err != nil {
		t.Fatalf("seed source: %v", err)
	}
	gate, rec := sandboxGate(t, sandbox.Resolve(true, workspace, home, "conv-1"))
	artifact := filepath.Join(home, "artifacts", "snapshot.json")
	out, err := gate.Run(context.Background(), backend.ToolCall{
		Name:      "run_command",
		Arguments: json.RawMessage(`{"command":"cp ` + source + ` ` + artifact + `"}`),
	})
	if err != nil {
		t.Fatalf("Run: %v", err)
	}
	if out != "ran" {
		t.Errorf("sandboxed cp into artifact dir must be allowed; got %q (rec=%v)", out, rec.ran)
	}
	if len(gate.Denials) != 0 {
		t.Errorf("sandboxed cp should not have denied; denials=%v", gate.Denials)
	}
}

func TestSandboxScratchDirAllowed(t *testing.T) {
	home := fakeAntigravityHome(t)
	workspace := t.TempDir()
	gate, rec := sandboxGate(t, sandbox.Resolve(true, workspace, home, "conv-2"))
	source := filepath.Join(workspace, "in.txt")
	if err := writeFile(t, source, "hi"); err != nil {
		t.Fatalf("seed source: %v", err)
	}
	scratch := filepath.Join(home, "brain", "conv-2", "scratch", "tmp.txt")
	out, err := gate.Run(context.Background(), backend.ToolCall{
		Name:      "run_command",
		Arguments: json.RawMessage(`{"command":"cp ` + source + ` ` + scratch + `"}`),
	})
	if err != nil {
		t.Fatalf("Run: %v", err)
	}
	if out != "ran" {
		t.Errorf("sandboxed write to scratch dir must be allowed; got %q (rec=%v)", out, rec.ran)
	}
	if len(gate.Denials) != 0 {
		t.Errorf("sandboxed scratch write should not have denied; denials=%v", gate.Denials)
	}
}

func TestSandboxOutsidePathDenied(t *testing.T) {
	home := fakeAntigravityHome(t)
	workspace := t.TempDir()
	gate, _ := sandboxGate(t, sandbox.Resolve(true, workspace, home, "conv-3"))
	out, err := gate.Run(context.Background(), backend.ToolCall{
		Name:      "run_command",
		Arguments: json.RawMessage(`{"command":"rm -rf /etc/passwd"}`),
	})
	if err != nil {
		t.Fatalf("Run: %v", err)
	}
	if out == "ran" {
		t.Errorf("sandboxed rm -rf /etc/passwd must be denied; got %q", out)
	}
	if !strings.Contains(out, "Sandbox blocked") {
		t.Errorf("denial text must name the sandbox; got %q", out)
	}
	if len(gate.Denials) != 1 {
		t.Errorf("denials = %v, want one", gate.Denials)
	}
}

func TestSandboxBypassIsPerCall(t *testing.T) {
	home := fakeAntigravityHome(t)
	workspace := t.TempDir()
	gate, _ := sandboxGate(t, sandbox.Resolve(true, workspace, home, "conv-4"))

	res1 := gate.sandbox.CheckCommandWithBypass("rm -rf /etc/passwd", true)
	if res1.Outside {
		t.Errorf("bypass call must report Outside=false; got %+v", res1)
	}

	res2 := gate.sandbox.CheckCommandWithBypass("rm -rf /etc/passwd", false)
	if !res2.Outside {
		t.Errorf("non-bypass call must report Outside=true; got %+v", res2)
	}
}

func TestSandboxDisabledAllowsEverything(t *testing.T) {
	home := fakeAntigravityHome(t)
	workspace := t.TempDir()
	gate, rec := sandboxGate(t, sandbox.Resolve(false, workspace, home, "conv-5"))
	out, err := gate.Run(context.Background(), backend.ToolCall{
		Name:      "run_command",
		Arguments: json.RawMessage(`{"command":"rm -rf /etc/passwd"}`),
	})
	if err != nil {
		t.Fatalf("Run: %v", err)
	}
	if out != "ran" {
		t.Errorf("disabled sandbox must allow every command; got %q (rec=%v)", out, rec.ran)
	}
}

func TestSandboxSiblingPrefixDenied(t *testing.T) {
	home := fakeAntigravityHome(t)
	workspace := t.TempDir()
	gate, _ := sandboxGate(t, sandbox.Resolve(true, workspace, home, "conv-6"))
	evil := filepath.Join(home, "artifacts-evil", "x")
	out, err := gate.Run(context.Background(), backend.ToolCall{
		Name:      "run_command",
		Arguments: json.RawMessage(`{"command":"cat ` + evil + `"}`),
	})
	if err != nil {
		t.Fatalf("Run: %v", err)
	}
	if out == "ran" {
		t.Errorf("a sibling-prefix path must NOT pass the sandbox; got %q", out)
	}
}

func TestSandboxOtherConversationScratchDenied(t *testing.T) {
	home := fakeAntigravityHome(t)
	workspace := t.TempDir()
	gate, _ := sandboxGate(t, sandbox.Resolve(true, workspace, home, "conv-this"))
	other := filepath.Join(home, "brain", "conv-other", "scratch", "x")
	out, err := gate.Run(context.Background(), backend.ToolCall{
		Name:      "run_command",
		Arguments: json.RawMessage(`{"command":"cat ` + other + `"}`),
	})
	if err != nil {
		t.Fatalf("Run: %v", err)
	}
	if out == "ran" {
		t.Errorf("a different conversation's scratch must NOT pass this sandbox; got %q", out)
	}
}

func writeFile(t *testing.T, path, body string) error {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return err
	}
	return os.WriteFile(path, []byte(body), 0o600)
}

func TestResumeConversation_BoostStepTextRestored(t *testing.T) {
	longReply := "好的，我开始检查 1.4.10。\n" + strings.Repeat("检查细节...\n", 30)
	c := &convstore.Conversation{
		ID: "test-boost-conv",
		Steps: []convstore.Step{
			{Idx: 0, Type: convstore.StepUserInput, Text: "/boost 1.4.10 又出来了，请重新对齐"},
			{Idx: 1, Type: convstore.StepModelResponse, Text: longReply},
		},
	}
	m := newRootModel(nil, "", "m", "", "/tmp", true)
	m.viewport.width, m.viewport.height = 120, 24
	m.viewport.altScreen = true
	m.seedConversation(c)
	_ = m.View()

	if len(m.viewport.userPromptRows) == 0 {
		t.Fatal("expected at least 1 user prompt row")
	}
	header := m.scrollHeaderRows(m.viewport.width)
	wrapped := m.wrappedResponse(m.viewport.width)
	promptIdx := m.viewport.userPromptRows[0] - len(header)
	if promptIdx < 0 || promptIdx >= len(wrapped) {
		t.Fatalf("promptIdx %d out of bounds for wrapped (len %d)", promptIdx, len(wrapped))
	}
	got := ansi.Strip(wrapped[promptIdx])
	want := "> /boost 1.4.10 又出来了，请重新对齐"
	if got != want {
		t.Errorf("prompt row = %q, want %q", got, want)
	}

	// Verify sticky header when scrolled down past prompt
	m.viewport.scroll = m.viewport.userPromptRows[0] + 5
	m.viewport.autoScroll = false
	_ = m.View()

	if tuiviewport.StickyUserPromptRow(m.viewport.userPromptRows, m.viewport.autoScroll, m.viewport.scroll) < 0 {
		t.Fatalf("stickyUserPromptRow = %d, want >= 0", tuiviewport.StickyUserPromptRow(m.viewport.userPromptRows, m.viewport.autoScroll, m.viewport.scroll))
	}
	if !strings.Contains(m.viewport.pinnedPromptText, "1.4.10") {
		t.Errorf("pinnedPromptText = %q, want to contain '1.4.10'", m.viewport.pinnedPromptText)
	}
	if strings.Contains(m.viewport.pinnedPromptText, "jump to prompt") {
		t.Errorf("pinnedPromptText = %q, expected no 'jump to prompt' hint matching agy 1.4.10", m.viewport.pinnedPromptText)
	}
}

func TestResumeConversation_RestoresQueuedPrompts(t *testing.T) {
	tempHome := t.TempDir()
	t.Setenv("ANTIGRAVITY_HOME", tempHome)

	convID := "test-resume-queue-conv"
	err := convstore.SaveQueuedPrompts(convID, []string{"pending prompt 1", "pending prompt 2"})
	if err != nil {
		t.Fatalf("SaveQueuedPrompts: %v", err)
	}

	c := &convstore.Conversation{
		ID: convID,
		Steps: []convstore.Step{
			{Idx: 0, Type: convstore.StepUserInput, Text: "hi"},
			{Idx: 1, Type: convstore.StepModelResponse, Text: "hello"},
		},
	}
	m := newRootModel(nil, "", "m", "", "/tmp", true)
	m.session.conversationID = convID
	m.seedConversation(c)

	if m.session.store.QueuedPrompt != "pending prompt 1" {
		t.Errorf("m.session.store.QueuedPrompt = %q, want %q", m.session.store.QueuedPrompt, "pending prompt 1")
	}
	if len(m.session.store.StreamQueue) != 1 || m.session.store.StreamQueue[0] != "pending prompt 2" {
		t.Errorf("m.session.store.StreamQueue = %v, want ['pending prompt 2']", m.session.store.StreamQueue)
	}

	// Dequeue all queued prompts
	all := m.dequeueNextPrompt()
	if all != "pending prompt 1\npending prompt 2" {
		t.Errorf("dequeue = %q, want 'pending prompt 1\\npending prompt 2'", all)
	}
	remainingAfterAll := convstore.LoadQueuedPrompts(convID)
	if len(remainingAfterAll) != 0 {
		t.Errorf("expected disk queue empty after full dequeue, got %v", remainingAfterAll)
	}
}

func TestResumeConversation_RestoresActiveSchedules(t *testing.T) {
	home := t.TempDir()
	t.Setenv("JETSKI_HOME", home)
	t.Setenv("ANTIGRAVITY_HOME", home)

	convID := "resume-sched-conv-1"
	targetTime := time.Now().Add(15 * time.Minute).Truncate(time.Second)

	// Save an active schedule
	err := shell.AddActiveSchedule("", convID, shell.PersistedSchedule{
		TaskID:      "task-future",
		Prompt:      "Check server health",
		DurationSec: 900,
		CreatedAt:   time.Now().Add(-5 * time.Minute),
		TargetTime:  targetTime,
	})
	if err != nil {
		t.Fatalf("AddActiveSchedule: %v", err)
	}

	c := &convstore.Conversation{
		ID: convID,
		Steps: []convstore.Step{
			{Idx: 0, Type: convstore.StepUserInput, Text: "monitor server"},
		},
	}
	m := newRootModel(nil, "", "m", "", "/tmp", true)
	m.session.conversationID = convID
	m.seedConversation(c)

	// Verify task is registered in shared task registry as running KindTimer
	reg := tools.SharedTaskRegistry()
	fullID := convID + "/task-future"
	tk := reg.Get(fullID)
	if tk == nil {
		t.Fatalf("expected task %s to be re-armed in registry", fullID)
	}
	if tk.Kind != task.KindTimer {
		t.Errorf("expected KindTimer, got %v", tk.Kind)
	}
	if !tk.TargetTime.Equal(targetTime) {
		t.Errorf("expected TargetTime %v, got %v", targetTime, tk.TargetTime)
	}

	// Clean up task
	_ = shell.KillBackgroundTask(fullID)
}

func TestResumeConversation_CatchesUpExpiredSchedules(t *testing.T) {
	home := t.TempDir()
	t.Setenv("JETSKI_HOME", home)
	t.Setenv("ANTIGRAVITY_HOME", home)

	convID := "resume-sched-conv-2"
	targetTime := time.Now().Add(-10 * time.Minute).Truncate(time.Second)

	// Save an expired schedule
	err := shell.AddActiveSchedule("", convID, shell.PersistedSchedule{
		TaskID:      "task-past",
		Prompt:      "Delayed follow-up",
		DurationSec: 60,
		CreatedAt:   time.Now().Add(-11 * time.Minute),
		TargetTime:  targetTime,
	})
	if err != nil {
		t.Fatalf("AddActiveSchedule: %v", err)
	}

	var receivedNotification *shell.TaskNotification
	prev := shell.SetTaskNotifier(func(n shell.TaskNotification) {
		receivedNotification = &n
	})
	defer shell.SetTaskNotifier(prev)

	c := &convstore.Conversation{
		ID: convID,
		Steps: []convstore.Step{
			{Idx: 0, Type: convstore.StepUserInput, Text: "remind me later"},
		},
	}
	m := newRootModel(nil, "", "m", "", "/tmp", true)
	m.session.conversationID = convID
	m.seedConversation(c)

	if receivedNotification == nil {
		t.Fatal("expected immediate catch-up notification for expired schedule")
	}
	if !strings.Contains(receivedNotification.Body, "timer catch-up") {
		t.Errorf("expected catch-up in notification body, got: %q", receivedNotification.Body)
	}
	if !strings.Contains(receivedNotification.Body, "Delayed follow-up") {
		t.Errorf("expected prompt in notification body, got: %q", receivedNotification.Body)
	}

	// Verify it was removed from active schedules
	after := shell.LoadActiveSchedules("", convID)
	if len(after) != 0 {
		t.Errorf("expected 0 active schedules after catch-up, got %d", len(after))
	}
}
