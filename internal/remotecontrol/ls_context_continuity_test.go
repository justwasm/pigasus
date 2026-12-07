package remotecontrol

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/justwasm/pigasus/internal/app/session/convstore"
	"github.com/justwasm/pigasus/internal/remotecontrol/cascades"
)

// contextDispatcher isolates the store and records what a real LS send replays.
func contextDispatcher(t *testing.T) (*Dispatcher, *promptRecorder) {
	t.Helper()
	t.Setenv("ANTIGRAVITY_HOME", t.TempDir())
	return newContextDispatcher(t)
}

// newContextDispatcher models a server restart without replacing its store.
func newContextDispatcher(t *testing.T) (*Dispatcher, *promptRecorder) {
	t.Helper()
	rec := &promptRecorder{reply: "completed"}
	d, err := NewDispatcher(Config{Session: NewSessionState("1.4.7"), MessageBackend: rec})
	if err != nil {
		t.Fatal(err)
	}
	return d, rec
}

// sendContextMessage exercises the same request shape used by the Web composer.
func sendContextMessage(t *testing.T, d *Dispatcher, id, text string, history []cascades.HistoryTurn) {
	t.Helper()
	turns := make([]map[string]string, 0, len(history))
	for _, turn := range history {
		turns = append(turns, map[string]string{"role": turn.Role, "text": turn.Text})
	}
	payload, err := json.Marshal(map[string]any{
		"cascadeId": id, "items": []map[string]string{{"text": text}},
		"cascadeConfig": map[string]any{"historyTurns": turns},
	})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := d.DispatchDirect(context.Background(), "SendUserCascadeMessage", string(payload)); err != nil {
		t.Fatal(err)
	}
}

func TestWebHistoryRestoresStoredToolEvidence(t *testing.T) {
	d, rec := contextDispatcher(t)
	steps := []convstore.Step{
		{Type: convstore.StepUserInput, Text: "fix the bug and commit"},
		{Type: convstore.StepModelResponse, Text: "checking tests"},
		{Type: convstore.StepToolCall, Status: lsStepStatusDone, ToolName: "run_command", ToolArgs: `{"CommandLine":"go test ./..."}`, ToolResult: "FAIL: context regression\nTaskId: verify-17"},
		{Type: convstore.StepModelResponse, Text: "verification failed; fixing next"},
	}
	for i := range steps {
		steps[i].Idx = int64(i)
	}
	if err := convstore.AppendConversationSteps("tools", "", steps); err != nil {
		t.Fatal(err)
	}
	for i := 0; i < 2; i++ {
		if i > 0 {
			d, rec = newContextDispatcher(t)
		}
		sendContextMessage(t, d, "tools", "continue", nil)
		history := rec.prompts[len(rec.prompts)-1].History
		found := false
		for _, turn := range history {
			if turn.Role == "tool" && turn.Text == steps[2].ToolResult {
				found = true
			}
		}
		if !found {
			t.Fatalf("restart=%v: backend history lost actual tool result: %+v", i > 0, history)
		}
	}
}

func TestWebHistoryUsesStoreNotStaleClientSnapshot(t *testing.T) {
	d, rec := contextDispatcher(t)
	seed := []cascades.HistoryTurn{{Role: "user", Text: "original task"}, {Role: "assistant", Text: "initial answer"}}
	if err := convstore.AppendConversationSteps("stale", "", []convstore.Step{
		{Type: convstore.StepUserInput, Text: seed[0].Text},
		{Idx: 1, Type: convstore.StepModelResponse, Text: seed[1].Text},
	}); err != nil {
		t.Fatal(err)
	}
	sendContextMessage(t, d, "stale", "new evidence", seed)
	for _, snapshot := range [][]cascades.HistoryTurn{nil, seed} {
		sendContextMessage(t, d, "stale", "continue", snapshot)
		history := rec.prompts[len(rec.prompts)-1].History
		found := false
		for _, turn := range history {
			found = found || turn.Text == "new evidence"
		}
		if !found {
			t.Fatalf("stale snapshot replaced newer stored turns: %+v", history)
		}
	}
}

func TestWebHistoryBootstrapSurvivesNextTurnAndRestart(t *testing.T) {
	d, rec := contextDispatcher(t)
	seed := []cascades.HistoryTurn{{Role: "user", Text: "imported task"}, {Role: "assistant", Text: "imported answer"}}
	if _, err := d.DispatchDirect(context.Background(), "StartCascade", `{"cascadeId":"imported"}`); err != nil {
		t.Fatal(err)
	}
	sendContextMessage(t, d, "imported", "first local message", seed)
	if len(rec.prompts[0].History) != 2 {
		t.Fatalf("bootstrap history = %+v", rec.prompts[0].History)
	}
	d, rec = newContextDispatcher(t)
	sendContextMessage(t, d, "imported", "continue after restart", nil)
	history := rec.prompts[0].History
	if len(history) != 4 || history[0].Text != "imported task" || history[2].Text != "first local message" {
		t.Fatalf("imported prefix or new turn disappeared: %+v", history)
	}
	if _, err := d.DispatchDirect(context.Background(), "StartCascade", `{"cascadeId":"separate"}`); err != nil {
		t.Fatal(err)
	}
	sendContextMessage(t, d, "separate", "unrelated task", nil)
	if got := rec.prompts[1].History; len(got) != 0 {
		t.Fatalf("another conversation inherited history: %+v", got)
	}
}

func TestWebHistoryBootstrapKeepsUnknownRolesAsProse(t *testing.T) {
	d, rec := contextDispatcher(t)
	if _, err := d.DispatchDirect(context.Background(), "StartCascade", `{"cascadeId":"prose-bootstrap"}`); err != nil {
		t.Fatal(err)
	}
	seed := []cascades.HistoryTurn{{Role: "tool", Text: "legacy evidence"}, {Role: " ASSISTANT ", Text: "earlier answer"}}
	for i := 0; i < 2; i++ {
		if i > 0 {
			d, rec = newContextDispatcher(t)
		}
		sendContextMessage(t, d, "prose-bootstrap", "continue", seed)
		history := rec.prompts[0].History
		if len(history) < 2 || history[0].Role != "user" || history[0].Text != seed[0].Text || history[1].Role != "assistant" || history[1].Text != seed[1].Text {
			t.Fatalf("bootstrap role changed across restart=%v: %+v", i > 0, history)
		}
	}
}

func TestWebHistoryDoesNotSilentlyTrimOldTurns(t *testing.T) {
	d, rec := contextDispatcher(t)
	steps := []convstore.Step{{Type: convstore.StepUserInput, Text: "must commit only the memory fix"}}
	for i := 0; i < 25; i++ {
		steps = append(steps,
			convstore.Step{Type: convstore.StepModelResponse, Text: fmt.Sprintf("answer %d", i)},
			convstore.Step{Type: convstore.StepUserInput, Text: fmt.Sprintf("continue %d", i)},
		)
	}
	large := strings.Repeat("evidence ", 14000)
	steps = append(steps, convstore.Step{Type: convstore.StepModelResponse, Text: large})
	for i := range steps {
		steps[i].Idx = int64(i)
	}
	if err := convstore.AppendConversationSteps("long", "", steps); err != nil {
		t.Fatal(err)
	}
	sendContextMessage(t, d, "long", "continue", nil)
	history := rec.prompts[0].History
	if len(history) != len(steps) || history[0].Text != steps[0].Text || history[len(history)-1].Text != strings.TrimSpace(large) {
		t.Fatalf("history was silently trimmed: got %d messages, want %d", len(history), len(steps))
	}
}

// historyQueueBackend parks the first turn while a stale snapshot is queued.
type historyQueueBackend struct {
	promptRecorder
	entered chan struct{}
	release chan struct{}
}

// SendStream records the prompt and publishes actual tool evidence before exit.
func (b *historyQueueBackend) SendStream(ctx context.Context, prompt cascades.Prompt, sink cascades.EventSink, opts cascades.SendOptions) (cascades.Result, error) {
	if len(b.prompts) == 0 {
		close(b.entered)
		select {
		case <-b.release:
		case <-ctx.Done():
			return cascades.Result{}, ctx.Err()
		}
		sink.OnToolCall(nil, cascades.ToolCall{Name: "run_command", Args: []byte(`{}`), Result: "FAIL: queued evidence", OK: true})
	}
	return b.promptRecorder.SendStream(ctx, prompt, sink, opts)
}

func TestWebHistoryQueuedSnapshotCannotEraseCompletedTurn(t *testing.T) {
	t.Setenv("ANTIGRAVITY_HOME", t.TempDir())
	be := &historyQueueBackend{promptRecorder: promptRecorder{reply: "first finished"}, entered: make(chan struct{}), release: make(chan struct{})}
	d, err := NewDispatcher(Config{Session: NewSessionState("test"), MessageBackend: be})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := d.DispatchDirect(context.Background(), "StartCascade", `{"cascadeId":"queued-history"}`); err != nil {
		t.Fatal(err)
	}
	first := make(chan error, 1)
	go func() {
		_, err := d.DispatchDirect(context.Background(), "SendUserCascadeMessage", `{"cascadeId":"queued-history","items":[{"text":"first message"}]}`)
		first <- err
	}()
	defer func() {
		close(be.release)
		select {
		case err := <-first:
			if err != nil {
				t.Error(err)
			}
		case <-time.After(10 * time.Second):
			t.Error("queued turn did not finish")
		}
	}()
	select {
	case <-be.entered:
	case <-time.After(10 * time.Second):
		t.Fatal("first turn did not start")
	}
	sendContextMessage(t, d, "queued-history", "queued message", []cascades.HistoryTurn{{Role: "user", Text: "stale snapshot"}})
	// Release here; defer consumes completion even when an assertion fails.
	be.release <- struct{}{}
	select {
	case err := <-first:
		first <- err
	case <-time.After(10 * time.Second):
		t.Fatal("queue did not drain")
	}
	if len(be.prompts) != 2 {
		t.Fatalf("backend prompts = %d", len(be.prompts))
	}
	found := false
	for _, turn := range be.prompts[1].History {
		found = found || turn.Role == "tool" && turn.Text == "FAIL: queued evidence"
		if turn.Text == "stale snapshot" {
			t.Fatal("queued snapshot overrode completed turn")
		}
	}
	if !found {
		t.Fatalf("queued turn lost completed tool result: %+v", be.prompts[1].History)
	}
}

func TestWebHistoryReadErrorDoesNotRunWithoutContext(t *testing.T) {
	d, rec := contextDispatcher(t)
	if _, err := d.DispatchDirect(context.Background(), "StartCascade", `{"cascadeId":"broken-history"}`); err != nil {
		t.Fatal(err)
	}
	if err := convstore.SaveConversation("broken-history", "", []convstore.Step{{Type: convstore.StepUserInput, Text: "must not forget"}}); err != nil {
		t.Fatal(err)
	}
	db, err := sql.Open("sqlite3", "file:"+convstore.ConversationPath("broken-history"))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec("DROP TABLE steps"); err != nil {
		db.Close()
		t.Fatal(err)
	}
	if err := db.Close(); err != nil {
		t.Fatal(err)
	}
	_, rpcErr := d.DispatchDirect(context.Background(), "SendUserCascadeMessage", `{"cascadeId":"broken-history","items":[{"text":"continue"}]}`)
	if rpcErr == nil || len(rec.prompts) != 0 {
		t.Fatalf("read failure must fail before backend execution: err=%v, prompts=%d", rpcErr, len(rec.prompts))
	}
}

// TestWebTurnPersistsExplicitProject checks both durable project indexes after a real send.
func TestWebTurnPersistsExplicitProject(t *testing.T) {
	d, _ := contextDispatcher(t)
	if _, err := d.DispatchDirect(context.Background(), "StartCascade", `{"cascadeId":"project-turn","projectEnvConfig":{"projectId":"workspace-project"}}`); err != nil {
		t.Fatal(err)
	}
	sendContextMessage(t, d, "project-turn", "Keep this project", nil)
	rows, err := convstore.ListSummaries()
	if err != nil {
		t.Fatal(err)
	}
	for _, row := range rows {
		if row.ConversationID == "project-turn" && row.ProjectID == "workspace-project" {
			return
		}
	}
	t.Fatalf("explicit project was not persisted: %+v", rows)
}
