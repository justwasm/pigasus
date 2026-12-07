package main

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"sync"

	tea "charm.land/bubbletea/v2"

	"github.com/justwasm/pigasus/configdir"
	"github.com/justwasm/pigasus/internal/app/session/convstore"
	"github.com/justwasm/pigasus/internal/core/cliflags"
	"github.com/justwasm/pigasus/internal/core/policy/hooks"
	"github.com/justwasm/pigasus/internal/core/policy/trust"
	"github.com/justwasm/pigasus/internal/features/models/catalog"
	"github.com/justwasm/pigasus/internal/tui"
	termcolor "github.com/justwasm/pigasus/internal/ui/render/color"
	"github.com/justwasm/pigasus/internal/ui/terminalapp"
)

// init keeps native runtime composition in the entry host, not the PTY UI.
func init() {
	cliflags.RegisterProvider("terminal", terminalSpec)
}

// terminalSpec preserves the shell command and adds the opt-in native workspace.
func terminalSpec() cliflags.SubcommandSpec {
	spec := terminalapp.SubcommandSpec()
	spec.Run = runTerminal
	return spec
}

// agentTabFactory opens agent tabs: real pigasus sessions hosted by the
// terminal model.
//
// The tab's content is the TUI's own RootModel, not a reimplementation of it,
// so a tab behaves like `pigasus` started in that directory. bind hands the
// session the terminal's message loop once the program exists — before that
// there is no loop for a turn's goroutines to report into.
type agentTabFactory struct {
	cwd            string
	model          string
	conversationID string

	mu      sync.Mutex
	send    func(tea.Msg)
	pending []agentTabBinding
	opened  int
}

// agentTabBinding associates a session's asynchronous sink with its tab ID.
type agentTabBinding struct {
	id    string
	model *tui.EmbeddedModel
}

// bind scopes all session goroutine messages before they enter the host loop.
func (b agentTabBinding) bind(send func(tea.Msg)) {
	b.model.SetSend(func(msg tea.Msg) {
		send(terminalapp.HostedMsg{ID: b.id, Msg: msg})
	})
}

func (f *agentTabFactory) open() (terminalapp.HostedTab, error) {
	f.mu.Lock()
	opened := f.opened
	f.opened++
	f.mu.Unlock()

	embedded, err := tui.NewEmbeddedModel(tui.EmbeddedOptions{
		Workspace:      f.cwd,
		Model:          f.model,
		ConversationID: f.conversationID,
		Out:            os.Stderr,
	})
	if err != nil {
		return terminalapp.HostedTab{}, err
	}
	id := fmt.Sprintf("agent-%d", opened+1)
	tab := terminalapp.HostedTab{
		ID: id,
		// Numbered, because several tabs share the kind: "agent" twice in the
		// chrome would be indistinguishable.
		Title:          fmt.Sprintf("agent %d", opened+1),
		Status:         "idle",
		ConversationID: embedded.CurrentConversationID(),
		Model:          embedded.RootModel,
		Close:          func() { f.close(id, embedded) },
	}
	binding := agentTabBinding{id: id, model: embedded}
	f.mu.Lock()
	f.pending = append(f.pending, binding)
	send := f.send
	f.mu.Unlock()
	if send != nil {
		binding.bind(send)
	}
	return tab, nil
}

// close drops the factory's reference before releasing a closed session.
func (f *agentTabFactory) close(id string, model *tui.EmbeddedModel) {
	f.mu.Lock()
	for i, binding := range f.pending {
		if binding.id == id {
			copy(f.pending[i:], f.pending[i+1:])
			f.pending[len(f.pending)-1] = agentTabBinding{}
			f.pending = f.pending[:len(f.pending)-1]
			break
		}
	}
	f.mu.Unlock()
	model.Close()
}

// bind makes the terminal's loop the sink for every session opened so far and
// every later one.
func (f *agentTabFactory) bind(send func(tea.Msg)) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.send = send
	for _, binding := range f.pending {
		binding.bind(send)
	}
}

// runTerminal selects the native workspace only after parsing shared options.
func runTerminal(out io.Writer, args []string) error {
	opts, help, err := terminalapp.ParseArgs(args)
	if err != nil {
		return err
	}
	if help || !opts.Workbench {
		return terminalapp.Run(out, args)
	}
	if out == nil {
		out = os.Stdout
	}
	cwd, accepted, err := workbenchWorkspace(opts.Cwd, os.Stdin, out)
	if err != nil || !accepted {
		return err
	}
	if err := checkWorkbenchHooks(cwd); err != nil {
		return err
	}
	model := opts.Model
	if model == "" {
		var unavailable string
		model, unavailable = catalog.ResolveEffectiveModel("")
		if unavailable != "" {
			fmt.Fprintf(out, "warning: configured model %q unavailable; using %s\n", unavailable, model)
		}
	}

	state, err := loadWorkbenchState(cwd)
	if err != nil {
		return err
	}
	if state == nil {
		state = &terminalapp.Snapshot{}
	}
	if len(state.Tabs) == 0 {
		state.Tabs = []terminalapp.TabSnapshot{{Kind: "agent", Title: "agent 1"}}
		state.ActiveID = state.Tabs[0].ID
		state.Tabs[0].ConversationID, _, _ = convstore.ResolveContinue(cwd)
	}

	factory := &agentTabFactory{cwd: cwd, model: model}
	opts.Cwd = cwd
	opts.NewHostedTab = factory.open

	backend := terminalapp.NewLocalBackend(cwd)
	terminalapp.ConfigureProxy(&opts, backend)
	m := terminalapp.NewModel(backend, opts)
	defer m.CloseAll()

	idMap := make(map[string]string, len(state.Tabs))
	for i, saved := range state.Tabs {
		focus := saved.ID == state.ActiveID
		switch saved.Kind {
		case "agent":
			factory.conversationID = saved.ConversationID
			tab, openErr := factory.open()
			factory.conversationID = ""
			if openErr != nil {
				return openErr
			}
			tab.Title = saved.Title
			if tab.ConversationID == "" {
				tab.ConversationID = saved.ConversationID
			}
			if _, err := m.AddHostedTab(tab); err != nil {
				tab.Close()
				return err
			}
			idMap[saved.ID] = tab.ID
		case "shell":
			info, createErr := m.RestoreShellTab(saved, focus)
			if createErr != nil {
				return createErr
			}
			idMap[saved.ID] = info.TerminalID
		default:
			return fmt.Errorf("unknown saved workbench tab kind %q", saved.Kind)
		}
		if i == 0 && len(state.Tabs) > 1 && state.ActiveID == "" {
			state.ActiveID = saved.ID
		}
	}
	if active := idMap[state.ActiveID]; active != "" {
		m.FocusTab(active)
	}

	prog := tea.NewProgram(m, tea.WithOutput(out), tea.WithColorProfile(termcolor.Resolve(os.Environ())))
	m.SetProgram(prog)
	factory.bind(prog.Send)
	_, runErr := prog.Run()
	if saveErr := saveWorkbenchState(cwd, m.Snapshot()); saveErr != nil {
		return saveErr
	}
	return runErr
}

type workbenchState struct {
	Version int    `json:"version"`
	Cwd     string `json:"cwd"`
	terminalapp.Snapshot
}

// workbenchStatePath returns the per-workspace state file path.
func workbenchStatePath(cwd string) string {
	home := configdir.Dir()
	if home == "" {
		return ""
	}
	sum := sha256.Sum256([]byte(cwd))
	return filepath.Join(home, "workbench", hex.EncodeToString(sum[:])+".json")
}

// loadWorkbenchState loads saved tabs only when the workspace still matches.
func loadWorkbenchState(cwd string) (*terminalapp.Snapshot, error) {
	path := workbenchStatePath(cwd)
	if path == "" {
		return nil, nil
	}
	data, err := os.ReadFile(path)
	if os.IsNotExist(err) {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("read workbench state: %w", err)
	}
	var saved workbenchState
	if err := json.Unmarshal(data, &saved); err != nil {
		return nil, fmt.Errorf("parse workbench state: %w", err)
	}
	if saved.Version != 1 || saved.Cwd != cwd {
		return nil, nil
	}
	return &saved.Snapshot, nil
}

// saveWorkbenchState atomically stores tabs for the selected workspace.
func saveWorkbenchState(cwd string, snapshot terminalapp.Snapshot) error {
	path := workbenchStatePath(cwd)
	if path == "" {
		return nil
	}
	if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
		return fmt.Errorf("create workbench state directory: %w", err)
	}
	data, err := json.Marshal(workbenchState{Version: 1, Cwd: cwd, Snapshot: snapshot})
	if err != nil {
		return fmt.Errorf("encode workbench state: %w", err)
	}
	tmp := path + ".tmp"
	if err := os.WriteFile(tmp, data, 0600); err != nil {
		return fmt.Errorf("write workbench state: %w", err)
	}
	if err := os.Rename(tmp, path); err != nil {
		_ = os.Remove(tmp)
		return fmt.Errorf("save workbench state: %w", err)
	}
	return nil
}

// checkWorkbenchHooks fails closed until the preview can run interactive hooks.
// Server sessions do not arm those hooks, so silently reusing that host would
// otherwise omit a configured user or organization tool gate.
func checkWorkbenchHooks(cwd string) error {
	registry := hooks.Load(cwd)
	if registry.Len() > 0 || len(registry.Problems) > 0 {
		return fmt.Errorf("native workbench preview does not yet support configured hooks; use the ordinary pigasus TUI (hooks were not disabled)")
	}
	return nil
}

// workbenchWorkspace checks the selected directory without changing process cwd.
func workbenchWorkspace(dir string, in io.Reader, out io.Writer) (string, bool, error) {
	if dir == "" {
		dir = "."
	}
	cwd, err := filepath.Abs(dir)
	if err != nil {
		return "", false, err
	}
	cwd, err = filepath.EvalSymlinks(cwd)
	if err != nil {
		return "", false, fmt.Errorf("workbench workspace: %w", err)
	}
	info, err := os.Stat(cwd)
	if err != nil {
		return "", false, err
	}
	if !info.IsDir() {
		return "", false, fmt.Errorf("workbench workspace %q is not a directory", cwd)
	}
	trusted, err := trust.IsWorkspaceTrusted(cwd)
	if err != nil {
		return "", false, fmt.Errorf("check workspace trust: %w", err)
	}
	if trusted {
		return cwd, true, nil
	}
	answer, err := trust.RunTrustPrompt(cwd, in, out)
	if err != nil || answer != trust.Accept {
		return cwd, false, err
	}
	if err := trust.AddTrustedWorkspace(cwd); err != nil {
		return "", false, fmt.Errorf("save workspace trust: %w", err)
	}
	return cwd, true, nil
}
