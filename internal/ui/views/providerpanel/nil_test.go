// nil_test.go — the nil-receiver rule for *Panel and *Form.
//
// Every method on the panel opens with a nil guard, because the TUI host can
// hold a nil panel (the surface is closed) and still deliver a key or a message
// to it. The package's other tests always hold a live panel, so a deleted guard
// leaves them green: `nilguard mutate ./internal/ui/views/providerpanel` found
// 34 survivors before this file existed.
//
// The assertions below are the documented answers, not just "does not panic" —
// a guard that returns the wrong zero value would satisfy a panic-only test.
package providerpanel

import (
	"context"
	"testing"

	tea "charm.land/bubbletea/v2"

	"github.com/justwasm/pigasus/internal/features/models"
	"github.com/justwasm/pigasus/internal/features/models/configtest"
)

// TestPanel_NilReceiverIsInert covers every (*Panel) method that carries a nil
// guard.
func TestPanel_NilReceiverIsInert(t *testing.T) {
	var p *Panel

	// State and reads.
	p.Reload() // must not panic
	if got := p.Rows(); got != nil {
		t.Errorf("nil Rows() = %v, want nil", got)
	}
	if got := p.RowCount(); got != 0 {
		t.Errorf("nil RowCount() = %d, want 0", got)
	}
	if row, ok := p.CurrentRow(); ok || row != (Row{}) {
		t.Errorf("nil CurrentRow() = (%v, %v), want (Row{}, false)", row, ok)
	}
	if got := p.TabBar(); got != "" {
		t.Errorf("nil TabBar() = %q, want empty", got)
	}
	if got := p.VerifyLine(); got != "" {
		t.Errorf("nil VerifyLine() = %q, want empty", got)
	}
	if got := p.Lines(20); got != nil {
		t.Errorf("nil Lines(20) = %v, want nil", got)
	}
	if got := p.oauthLines(20); got != nil {
		t.Errorf("nil oauthLines(20) = %v, want nil", got)
	}

	// Writers are no-ops; none of them may change a read above.
	p.Notice("hello")
	p.SetVerifyResult(models.VerifyResult{})
	p.moveCursor(1)

	// Keys: the panel reports "not handled" and yields no command.
	if handled, cmd := p.HandleKey(tea.Key{}); handled || cmd != nil {
		t.Errorf("nil HandleKey = (%v, %v), want (false, nil)", handled, cmd)
	}
	if handled, cmd := p.handleFormKey(tea.Key{}); handled || cmd != nil {
		t.Errorf("nil handleFormKey = (%v, %v), want (false, nil)", handled, cmd)
	}
	if handled, cmd := p.handleOAuthKey(tea.Key{}); handled || cmd != nil {
		t.Errorf("nil handleOAuthKey = (%v, %v), want (false, nil)", handled, cmd)
	}
	if cmd := p.HandlePaste("text"); cmd != nil {
		t.Errorf("nil HandlePaste = %v, want nil", cmd)
	}
	if cmd := p.closePanel(); cmd != nil {
		t.Errorf("nil closePanel = %v, want nil", cmd)
	}

	// The forms. Every opener and mutator is a no-op on a nil panel.
	p.openEditForm()
	p.openAddForm()
	p.openAddModelForm()
	p.openForm(FormProvider, "id", "", nil)
	p.formMove(1)
	p.formStore()
	p.formCycle(1)
	p.formSync()

	// The write path.
	if cmd := p.saveForm(); cmd != nil {
		t.Errorf("nil saveForm = %v, want nil", cmd)
	}
	p.deleteRow()
	if cmd := p.startVerify(models.ProviderConfig{}, "", "", ""); cmd != nil {
		t.Errorf("nil startVerify = %v, want nil", cmd)
	}
	p.ApplyVerifyMsg(VerifyMsg{})
	if cmd := p.verifySelectedProvider(); cmd != nil {
		t.Errorf("nil verifySelectedProvider = %v, want nil", cmd)
	}
	if cmd := p.verifyForm(); cmd != nil {
		t.Errorf("nil verifyForm = %v, want nil", cmd)
	}

	// startOAuth carries no guard of its own: its first receiver touch is
	// p.Notice, which is itself nil-safe, and Initiate answers a synchronous
	// error for an unknown provider without any network call. An unknown
	// provider name keeps this deterministic.
	if cmd := p.startOAuth("no-such-provider"); cmd != nil {
		t.Errorf("nil startOAuth = %v, want nil", cmd)
	}
	// submitOAuthCode answers (true, nil): "handled, nothing to run". The
	// panel owns the key either way, so a nil panel must not let a paste fall
	// through to whatever is behind it.
	if handled, cmd := p.submitOAuthCode("code"); !handled || cmd != nil {
		t.Errorf("nil submitOAuthCode = (%v, %v), want (true, nil)", handled, cmd)
	}
	p.ApplyOAuthResultMsg(OAuthResultMsg{})
	if cmd := p.ApplyOAuthTick(); cmd != nil {
		t.Errorf("nil ApplyOAuthTick = %v, want nil", cmd)
	}
	// pollOAuthCmd carries no nil guard on purpose: it only builds a closure,
	// and the closure reads the DeviceAuth it was given. Called on a nil panel
	// it still returns a command, so nothing here should be asserted about the
	// receiver — the point of the call is that it does not dereference one.
	if cmd := p.pollOAuthCmd(context.Background(), nil); cmd == nil {
		t.Error("pollOAuthCmd returned nil; it always builds a command")
	}
}

// TestForm_NilReceiverAnswersTheZeroValue covers every (*Form) accessor.
//
// Field and HasChoice guarded; Title, Value and IntValue did not, and all three
// dereference the form (Title reads f.Kind, Value ranges over f.Fields). The
// panel reads them while rendering, so a nil form is reachable whenever the
// surface draws before a form is open.
func TestForm_NilReceiverAnswersTheZeroValue(t *testing.T) {
	var f *Form

	if f.HasChoice() {
		t.Error("nil HasChoice = true, want false")
	}
	// FormField carries a slice, so it is not comparable with ==; check the
	// fields that identify "no field" instead.
	if got := f.Field(); got.Label != "" || got.Value != "" || got.Kind != FieldText {
		t.Errorf("nil Field() = %+v, want the zero field", got)
	}
	if got := f.Title(); got != "" {
		t.Errorf("nil Title() = %q, want empty", got)
	}
	if got := f.Value(FieldName); got != "" {
		t.Errorf("nil Value(%q) = %q, want empty", FieldName, got)
	}
	if got := f.IntValue(FieldCompactThreshold); got != 0 {
		t.Errorf("nil IntValue(%q) = %d, want 0", FieldCompactThreshold, got)
	}
}

// TestPanel_NilSeamsAreInert pins the Seams contract stated in the type's doc:
// a panel built without a seam behaves as if the seam answered "nothing
// happened". The nil panel reaches the same answer through its own guard, so
// this test holds the seam half.
func TestPanel_NilSeamsAreInert(t *testing.T) {
	p := New(Seams{})
	if p == nil {
		t.Fatal("New returned nil")
	}
	// No seam set: the panel must still answer rather than dereference.
	if got := p.readClipboard(); got != "" {
		t.Errorf("readClipboard with no seam = %q, want empty", got)
	}
	if err := p.writeClipboard("x"); err != nil {
		t.Errorf("writeClipboard with no seam = %v, want nil", err)
	}
	if err := p.openBrowser("https://example.com"); err != nil {
		t.Errorf("openBrowser with no seam = %v, want nil", err)
	}
}

// TestPanel_SaveOAuthTokenOnNilWritesNothing pins that this guard is not
// cosmetic. saveOAuthToken writes the provider through models.ProviderEditor,
// so a nil panel without the guard would persist a credential into the user's
// configuration file — a side effect that outlives the panel. The test asserts
// the file was left alone, not merely that the call returned nil.
func TestPanel_SaveOAuthTokenOnNilWritesNothing(t *testing.T) {
	configtest.Isolate(t)

	before, err := models.ProviderEditor().List()
	if err != nil {
		t.Fatalf("list before: %v", err)
	}

	var p *Panel
	if cmd := p.saveOAuthToken("acme", "token-123", false); cmd != nil {
		t.Errorf("nil saveOAuthToken = %v, want nil", cmd)
	}

	after, err := models.ProviderEditor().List()
	if err != nil {
		t.Fatalf("list after: %v", err)
	}
	if len(before) != len(after) {
		t.Fatalf("provider count changed %d -> %d: a nil panel wrote configuration", len(before), len(after))
	}
	if _, ok := after["acme"]; ok {
		t.Errorf("a nil panel persisted provider %q", "acme")
	}
}
