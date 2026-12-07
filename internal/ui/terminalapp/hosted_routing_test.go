package terminalapp

import (
	"reflect"
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"
)

// routedTextMsg represents an asynchronous update owned by one hosted session.
type routedTextMsg string

// routedModel renders events and returns delayed follow-ups to exercise routing.
type routedModel struct {
	text string
}

// Init exercises the same ownership rule as update commands.
func (m *routedModel) Init() tea.Cmd {
	return func() tea.Msg { return routedTextMsg("initialized") }
}

// Update records text and emits a follow-up for keyboard input.
func (m *routedModel) Update(msg tea.Msg) (tea.Model, tea.Cmd) {
	switch msg := msg.(type) {
	case routedTextMsg:
		m.text += " " + string(msg)
	case tea.KeyPressMsg:
		return m, tea.Batch(
			func() tea.Msg { return routedTextMsg("delayed-one") },
			func() tea.Msg { return routedTextMsg("delayed-two") },
		)
	}
	return m, nil
}

// View exposes actual received output in the host's viewport.
func (m *routedModel) View() tea.View { return tea.NewView(m.text) }

// TestHostedCommandsStayWithOwner checks Init, nested commands and stale events.
func TestHostedCommandsStayWithOwner(t *testing.T) {
	host := NewModel(nil, Options{})
	host.Update(tea.WindowSizeMsg{Width: 100, Height: 24})
	for _, id := range []string{"first", "second"} {
		if _, err := host.AddHostedTab(HostedTab{ID: id, Title: id, Model: &routedModel{}}); err != nil {
			t.Fatal(err)
		}
	}
	for _, msg := range flattenCmds(t, host.Init()) {
		host.Update(msg)
	}
	host.Update(tea.KeyPressMsg{Code: '1', Mod: tea.ModAlt})
	if got := ansi.Strip(host.View().Content); !strings.Contains(got, "initialized") {
		t.Fatalf("background Init did not reach its owner:\n%s", got)
	}
	_, cmd := host.Update(tea.KeyPressMsg{Code: 'x', Text: "x"})
	host.Update(tea.KeyPressMsg{Code: '2', Mod: tea.ModAlt})
	for _, msg := range flattenCmds(t, cmd) {
		host.Update(msg)
	}
	host.Update(HostedMsg{ID: "first", Msg: routedTextMsg("stream-chunk")})
	if got := ansi.Strip(host.View().Content); strings.Contains(got, "delayed-") || strings.Contains(got, "stream-chunk") {
		t.Fatalf("background output leaked into active tab:\n%s", got)
	}
	host.Update(tea.KeyPressMsg{Code: '1', Mod: tea.ModAlt})
	got := ansi.Strip(host.View().Content)
	for _, want := range []string{"delayed-one", "delayed-two", "stream-chunk"} {
		if !strings.Contains(got, want) {
			t.Fatalf("owner frame missing %q:\n%s", want, got)
		}
	}
	host.Update(tea.KeyPressMsg{Code: 'w', Mod: tea.ModAlt})
	host.Update(HostedMsg{ID: "first", Msg: routedTextMsg("closed-tab-output")})
	if got := ansi.Strip(host.View().Content); strings.Contains(got, "closed-tab-output") || len(host.hosted) != 1 {
		t.Fatalf("closed tab event was delivered or resurrected tab:\n%s", got)
	}
}

// TestHostedCommandRuntimeControls ensures scoping does not hide terminal I/O.
func TestHostedCommandRuntimeControls(t *testing.T) {
	for _, cmd := range []tea.Cmd{tea.ReadClipboard, tea.RequestWindowSize, tea.ClearScreen, tea.SetClipboard("copy"), tea.Raw("raw"), tea.Suspend, tea.Interrupt} {
		original := cmd()
		got := containHostedQuit("first", func() tea.Msg { return original })()
		if !reflect.DeepEqual(got, original) {
			t.Errorf("runtime control %T was wrapped as %T", original, got)
		}
	}
	// Public input messages are model events even if they originate in a Cmd.
	msg := containHostedQuit("first", func() tea.Msg { return tea.PasteMsg{Content: "paste"} })()
	if got, ok := msg.(HostedMsg); !ok || got.ID != "first" {
		t.Fatalf("paste command result lost its owner: %#v", msg)
	}
}

// TestHostedSequenceScopesResultsAndQuit inspects the commands handed to the sequence runner.
func TestHostedSequenceScopesResultsAndQuit(t *testing.T) {
	cmd := containHostedQuit("first", tea.Sequence(
		func() tea.Msg { return routedTextMsg("ordered") },
		tea.Quit,
	))
	sequence := reflect.ValueOf(cmd())
	if !sequence.Type().ConvertibleTo(reflect.TypeFor[[]tea.Cmd]()) {
		t.Fatalf("scoped sequence became %s", sequence.Type())
	}
	children := sequence.Convert(reflect.TypeFor[[]tea.Cmd]()).Interface().([]tea.Cmd)
	if got, ok := children[0]().(HostedMsg); !ok || got.ID != "first" || got.Msg != routedTextMsg("ordered") {
		t.Fatalf("sequence event lost owner: %#v", got)
	}
	if got, ok := children[1]().(hostedTabExitMsg); !ok || got.ID != "first" {
		t.Fatalf("sequence quit escaped: %#v", got)
	}
}
