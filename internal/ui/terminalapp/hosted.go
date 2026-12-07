package terminalapp

import (
	"errors"
	"go/token"
	"reflect"
	"strings"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"

	"github.com/justwasm/pigasus/rcterminal"
)

var (
	errHostedIDRequired = errors.New("terminal: a hosted tab needs an ID")
	errHostedIDTaken    = errors.New("terminal: that tab ID is already in use")
)

// HostedTab is a tab whose content is a model rather than a PTY.
//
// The model is a plain tea.Model, so the host can put a whole pigasus TUI in a
// tab without the terminal package knowing what a TUI is. The extra methods are
// what the shared chrome needs: a label, a status word, the size to lay out at,
// and a teardown that runs when the tab closes.
type HostedTab struct {
	// ID identifies the tab. It must not collide with a PTY session id.
	ID string
	// ConversationID identifies the persisted agent conversation, when present.
	ConversationID string
	// Title is the chrome label.
	Title string
	// Status is the short badge shown for the active tab ("idle", "working").
	Status string
	// Model renders and updates the tab's content at the size it is given.
	// Models implementing ProgramStatus() *tea.ProgramStatus also report live
	// status in the shared chrome, including while their tab is unfocused.
	Model tea.Model
	// Close releases whatever the model holds. Nil is allowed.
	Close func()
}

// hostedState is one hosted tab plus its last laid-out size.
type hostedState struct {
	HostedTab
	width, height int
}

// programStatus reads a hosted model's state without rendering hidden views.
func (h *hostedState) programStatus() *tea.ProgramStatus {
	if reporter, ok := h.Model.(interface{ ProgramStatus() *tea.ProgramStatus }); ok {
		return reporter.ProgramStatus()
	}
	return nil
}

// tabProgramStatus converts the hosted report for the shared terminal chrome.
func (h *hostedState) tabProgramStatus() *rcterminal.ProgramStatus {
	status := h.programStatus()
	if status == nil {
		return nil
	}
	return &rcterminal.ProgramStatus{
		State: string(status.State), Kind: string(status.Kind), App: status.App,
		ID: status.ID, Title: status.Title, Message: status.Message,
	}
}

// hostedTabIndex returns the index of the hosted tab with id, or -1.
func (m *Model) hostedTabIndex(id string) int {
	for i, h := range m.hosted {
		if h.ID == id {
			return i
		}
	}
	return -1
}

// activeHosted returns the hosted tab that is currently shown, if any.
func (m *Model) activeHosted() *hostedState {
	if m.activeID == "" {
		return nil
	}
	if i := m.hostedTabIndex(m.activeID); i >= 0 {
		return m.hosted[i]
	}
	return nil
}

// AddHostedTab appends a hosted tab and focuses it.
//
// The tab becomes the active tab, which is what a user expects from "open a
// new tab"; `activeSession` returns nil while a hosted tab is active, and every
// PTY-only path already guards on that.
// AddHostedTab appends a hosted tab and focuses it, returning the command its
// model wants run (its layout and Init). Before the program starts the commands
// are queued for Model.Init, so a startup tab is initialised exactly once.
func (m *Model) AddHostedTab(tab HostedTab) (tea.Cmd, error) {
	if tab.ID == "" {
		return nil, errHostedIDRequired
	}
	if m.hostedTabIndex(tab.ID) >= 0 {
		return nil, errHostedIDTaken
	}
	if _, ok := m.sessions[tab.ID]; ok {
		return nil, errHostedIDTaken
	}
	m.hosted = append(m.hosted, &hostedState{HostedTab: tab})
	m.tabOrder = append(m.tabOrder, tab.ID)
	m.activeID = tab.ID
	layoutCmd := m.layoutActiveHosted()
	var initCmd tea.Cmd
	if tab.Model != nil {
		initCmd = containHostedQuit(tab.ID, tab.Model.Init())
	}
	cmd := tea.Batch(layoutCmd, initCmd)
	if !m.initDone {
		m.pendingInit = append(m.pendingInit, cmd)
		return nil, nil
	}
	return cmd, nil
}

// layoutActiveHosted gives the active hosted tab the rows below the chrome and
// forwards the resulting window size to its model, preserving its commands.
func (m *Model) layoutActiveHosted() tea.Cmd {
	h := m.activeHosted()
	if h == nil {
		return nil
	}
	width := m.width
	if width < 20 {
		width = 80
	}
	height := max(1, m.height-chromeReservedRows)
	if h.width == width && h.height == height || h.Model == nil {
		h.width, h.height = width, height
		return nil
	}
	h.width, h.height = width, height
	return m.updateHosted(h.ID, tea.WindowSizeMsg{Width: width, Height: height})
}

// renderHosted renders the active hosted tab once per frame.
//
// The view is rendered here and not by the caller because a hosted model's View
// is expensive and stateful (the TUI memoises inside it): rendering it twice per
// frame — once for the body, once for the cursor — halves the frame rate and can
// make the two reads disagree.
func (m *Model) renderHosted() (body []string, cursor *tea.Cursor, keyboard tea.KeyboardEnhancements) {
	h := m.activeHosted()
	if h == nil || h.Model == nil {
		return nil, nil, tea.KeyboardEnhancements{}
	}
	view := h.Model.View()
	width := max(1, h.width)
	height := max(1, h.height)
	content := view.Content
	var rows []string
	if content != "" {
		rows = strings.Split(content, "\n")
	}
	if len(rows) > height {
		rows = rows[:height]
	}
	out := make([]string, 0, height)
	for _, r := range rows {
		line := ansi.Truncate(r, width, "")
		if pad := width - ansi.StringWidth(line); pad > 0 {
			line += strings.Repeat(" ", pad)
		}
		out = append(out, line)
	}
	blank := strings.Repeat(" ", width)
	for len(out) < height {
		out = append(out, blank)
	}
	if view.Cursor != nil {
		// The hosted frame starts at row 0 of the body, which sits below the
		// chrome; without the offset the caret lands a row above its composer.
		c := *view.Cursor
		c.Y += chromeReservedRows
		cursor = &c
	}
	return out, cursor, view.KeyboardEnhancements
}

// HostedMsg routes a session's asynchronous message to its owning tab, even
// after focus changes. Messages for closed tabs are discarded.
type HostedMsg struct {
	ID  string
	Msg tea.Msg
}

// updateHostedActive forwards terminal input to the focused hosted model.
func (m *Model) updateHostedActive(msg tea.Msg) tea.Cmd {
	return m.updateHosted(m.activeID, msg)
}

// updateHosted delivers a session event without changing the focused tab.
func (m *Model) updateHosted(id string, msg tea.Msg) tea.Cmd {
	i := m.hostedTabIndex(id)
	if i < 0 || m.hosted[i].Model == nil {
		return nil
	}
	h := m.hosted[i]
	model, cmd := h.Model.Update(msg)
	if model != nil {
		h.Model = model
	}
	return containHostedQuit(h.ID, cmd)
}

// hostedTabExitMsg asks the host to close one hosted tab.
//
// A hosted model quitting means its own session ended — Ctrl+C twice in an
// agent tab, /exit — not that the whole terminal should go away. The model does
// not know it is hosted, and it must keep behaving exactly like the CLI, so the
// translation lives here rather than in the hosted model.
type hostedTabExitMsg struct{ ID string }

// containHostedQuit scopes command results to their owner and translates quit
// into closing that tab. Runtime commands must remain visible to Bubble Tea.
func containHostedQuit(id string, cmd tea.Cmd) tea.Cmd {
	if cmd == nil {
		return nil
	}
	return func() tea.Msg { return scopeHostedMessage(id, cmd()) }
}

// scopeHostedMessage preserves runtime command trees while tagging model events.
func scopeHostedMessage(id string, msg tea.Msg) tea.Msg {
	switch msg := msg.(type) {
	case nil:
		return nil
	case tea.QuitMsg:
		return hostedTabExitMsg{ID: id}
	case tea.RawMsg, tea.SuspendMsg, tea.InterruptMsg:
		return msg
	case tea.BatchMsg:
		return tea.BatchMsg(scopeHostedCommands(id, msg))
	}
	// Bubble Tea's runtime controls (clipboard queries, terminal writes, exec)
	// are private message types. Its private sequence type also contains Cmds:
	// rebuild it through the public API so nested results keep their owner.
	typ := reflect.TypeOf(msg)
	if typ.PkgPath() == reflect.TypeFor[tea.QuitMsg]().PkgPath() && !token.IsExported(typ.Name()) {
		cmdsType := reflect.TypeFor[[]tea.Cmd]()
		if typ.ConvertibleTo(cmdsType) {
			cmds := reflect.ValueOf(msg).Convert(cmdsType).Interface().([]tea.Cmd)
			return tea.Sequence(scopeHostedCommands(id, cmds)...)()
		}
		return msg
	}
	return HostedMsg{ID: id, Msg: msg}
}

// scopeHostedCommands tags every leaf of a runtime command group.
func scopeHostedCommands(id string, cmds []tea.Cmd) []tea.Cmd {
	wrapped := make([]tea.Cmd, len(cmds))
	for i, cmd := range cmds {
		wrapped[i] = containHostedQuit(id, cmd)
	}
	return wrapped
}

// closeHostedTab removes a hosted tab, releasing its model.
func (m *Model) closeHostedTab(id string) tea.Cmd {
	i := m.hostedTabIndex(id)
	if i < 0 {
		return nil
	}
	h := m.hosted[i]
	if h.Close != nil {
		h.Close()
	}
	m.hosted = append(m.hosted[:i], m.hosted[i+1:]...)
	pos := tabPosition(m.tabOrder, id)
	m.tabOrder = removeID(m.tabOrder, id)
	wasActive := m.activeID == id
	if wasActive {
		m.activeID = ""
	}
	// The last tab closing exits, whichever kind it was; otherwise focus a
	// neighbour — the tab that took the closed one's slot, else the one before.
	if !m.focusTabAfterClose(pos) {
		m.quitting = true
		return tea.Quit
	}
	if wasActive {
		return m.relayoutActiveTab()
	}
	return nil
}

// tabPosition returns the index id currently occupies in the tab order, or the
// order's length when id is absent, so callers can describe the slot a closed
// tab leaves behind.
func tabPosition(ids []string, id string) int {
	for i, existing := range ids {
		if existing == id {
			return i
		}
	}
	return len(ids)
}

// focusTabAfterClose focuses the tab that filled the closed tab's slot, else the
// one before it, and reports whether any tab remains. Callers remove the closed
// tab from sessions/hosted and tabOrder first, then relayout what this selects.
func (m *Model) focusTabAfterClose(pos int) bool {
	if len(m.tabOrder) == 0 {
		m.activeID = ""
		return false
	}
	if m.activeID != "" && (m.hostedTabIndex(m.activeID) >= 0 || m.sessions[m.activeID] != nil) {
		return true
	}
	if pos < len(m.tabOrder) {
		m.activeID = m.tabOrder[pos]
	} else {
		m.activeID = m.tabOrder[len(m.tabOrder)-1]
	}
	return true
}

// allTabIDs is the ordered tab list the chrome draws, in creation order across
// both kinds — the same contract a browser's tab strip has.
func (m *Model) allTabIDs() []string {
	if len(m.tabOrder) == 0 {
		return nil
	}
	return append([]string(nil), m.tabOrder...)
}

// removeID returns ids without the first occurrence of id.
func removeID(ids []string, id string) []string {
	for i, existing := range ids {
		if existing == id {
			return append(ids[:i:i], ids[i+1:]...)
		}
	}
	return ids
}
