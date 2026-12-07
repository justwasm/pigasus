package terminalapp

import (
	"strings"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"

	"github.com/justwasm/pigasus/internal/infra/agyproxy"
)

type mouseProbeModel struct {
	probeModel
	clicks []tea.Mouse
}

func (p *mouseProbeModel) Update(msg tea.Msg) (tea.Model, tea.Cmd) {
	if click, ok := msg.(tea.MouseClickMsg); ok {
		p.clicks = append(p.clicks, click.Mouse())
		return p, nil
	}
	return p.probeModel.Update(msg)
}

func menuButtonX(t *testing.T, m *Model) int {
	t.Helper()
	top := ansi.Strip(m.chromeLine())
	idx := strings.Index(top, "[≡ Menu]")
	if idx < 0 {
		t.Fatalf("chrome missing [≡ Menu]: %q", top)
	}
	return ansi.StringWidth(top[:idx])
}

func TestHostedTabMenuClickToggleAndActions(t *testing.T) {
	fb := newFakeBackend()
	probe := &mouseProbeModel{probeModel: probeModel{name: "agent"}}
	opened := 0
	factory := func() (HostedTab, error) {
		opened++
		return HostedTab{
			ID:     "agent-" + itoa(opened),
			Title:  "agent " + itoa(opened),
			Status: "idle",
			Model:  probe,
		}, nil
	}
	proxy := NewProxyControllerWithStarter(false, "", func() (string, func(), error) {
		return "http://127.0.0.1:43210", func() {}, nil
	})
	defer proxy.Close()

	m := NewModel(fb, Options{
		Cwd:          "/tmp",
		NewHostedTab: factory,
		ExtraEnv:     []string{"PIGASUS_TERMINAL_SOCKET=/tmp/test.sock"},
		Proxy:        proxy,
	})
	m.Update(tea.WindowSizeMsg{Width: 100, Height: 30})
	first, err := factory()
	if err != nil {
		t.Fatal(err)
	}
	if _, err := m.AddHostedTab(first); err != nil {
		t.Fatal(err)
	}
	m.Update(tea.WindowSizeMsg{Width: 100, Height: 30})

	// 1. Clicking [≡ Menu] while on the hosted agent tab opens the menu.
	mx := menuButtonX(t, m)
	m.Update(tea.MouseClickMsg(tea.Mouse{X: mx + 1, Y: 0, Button: tea.MouseLeft}))
	if !m.MenuOpen() {
		t.Fatal("clicking [≡ Menu] on hosted agent tab did not open menu")
	}
	frame := ansi.Strip(m.View().Content)
	for _, want := range []string{"Terminal Menu", "New Agent", "New Terminal", "Rename Session", "Shell Auto-Proxy: ON", "http://127.0.0.1:43210 (auto)"} {
		if !strings.Contains(frame, want) {
			t.Fatalf("hosted menu missing %q:\n%s", want, frame)
		}
	}
	if strings.Contains(frame, "Copy Mode") {
		t.Fatalf("hosted agent menu should not offer PTY Copy Mode:\n%s", frame)
	}
	if view := m.View(); view.MouseMode != tea.MouseModeAllMotion {
		t.Fatalf("open menu mouse mode = %v, want all-motion events for hover", view.MouseMode)
	}
	var hoverHit *menuHitRect
	for _, hit := range m.menuHits {
		if hit.index == 1 {
			cp := hit
			hoverHit = &cp
			break
		}
	}
	if hoverHit == nil {
		t.Fatal("menu missing second item hit rect")
	}
	m.Update(tea.MouseMotionMsg(tea.Mouse{X: hoverHit.startX + 1, Y: hoverHit.row, Button: tea.MouseNone}))
	hovered := ansi.Strip(m.View().Content)
	if !strings.Contains(m.View().Content, "\x1b[7m") {
		t.Fatalf("hovering menu item did not render reverse-video highlight:\n%s", hovered)
	}

	// 2. Clicking outside the menu closes it without forwarding the click to the hosted model.
	m.Update(tea.MouseClickMsg(tea.Mouse{X: 2, Y: 5, Button: tea.MouseLeft}))
	if m.MenuOpen() {
		t.Fatal("clicking outside menu did not close it")
	}
	if len(probe.clicks) != 0 {
		t.Fatalf("click outside open menu leaked to hosted model: %+v", probe.clicks)
	}

	// 3. Clicking [≡ Menu] twice toggles open then closed.
	m.Update(tea.MouseClickMsg(tea.Mouse{X: mx + 1, Y: 0, Button: tea.MouseLeft}))
	if !m.MenuOpen() {
		t.Fatal("second open click failed")
	}
	m.Update(tea.MouseClickMsg(tea.Mouse{X: mx + 1, Y: 0, Button: tea.MouseLeft}))
	if m.MenuOpen() {
		t.Fatal("clicking [≡ Menu] while open did not toggle menu closed")
	}

	// 4. F10 opens menu on hosted tab, Esc closes it without leaking Esc to hosted model.
	keysBefore := len(probe.keys)
	m.Update(tea.KeyPressMsg(tea.Key{Code: tea.KeyF10}))
	if !m.MenuOpen() {
		t.Fatal("F10 did not open menu on hosted tab")
	}
	m.Update(tea.KeyPressMsg(tea.Key{Code: tea.KeyEsc}))
	if m.MenuOpen() {
		t.Fatal("Esc did not close menu on hosted tab")
	}
	if len(probe.keys) != keysBefore {
		t.Fatalf("menu keys leaked to hosted model: %v", probe.keys[keysBefore:])
	}

	// 5. Clicking "Shell Auto-Proxy: ON" toggles it OFF while keeping menu open and preserving socket env.
	m.Update(tea.MouseClickMsg(tea.Mouse{X: mx + 1, Y: 0, Button: tea.MouseLeft}))
	_ = m.View()
	var toggleHit *menuHitRect
	items := m.menuItems()
	for _, h := range m.menuHits {
		if items[h.index].kind == menuItemToggleProxy {
			cp := h
			toggleHit = &cp
			break
		}
	}
	if toggleHit == nil {
		t.Fatal("menu missing Shell Auto-Proxy hit rect")
	}
	m.Update(tea.MouseClickMsg(tea.Mouse{X: toggleHit.startX + 1, Y: toggleHit.row, Button: tea.MouseLeft}))
	if !m.MenuOpen() {
		t.Fatal("toggling Shell Auto-Proxy should keep menu open")
	}
	if proxy.AutoInject() {
		t.Fatal("expected Shell Auto-Proxy to toggle OFF")
	}
	if got := ansi.Strip(m.View().Content); !strings.Contains(got, "Shell Auto-Proxy: OFF") {
		t.Fatalf("menu did not update to Shell Auto-Proxy: OFF:\n%s", got)
	}

	// 6. Clicking "New Terminal" in the menu opens a bash/PTY tab and closes the menu.
	var newShellHit *menuHitRect
	items = m.menuItems()
	for _, h := range m.menuHits {
		if items[h.index].kind == menuItemNewShell {
			cp := h
			newShellHit = &cp
			break
		}
	}
	if newShellHit == nil {
		t.Fatal("menu missing New Terminal hit rect")
	}
	m.Update(tea.MouseClickMsg(tea.Mouse{X: newShellHit.startX + 1, Y: newShellHit.row, Button: tea.MouseLeft}))
	if m.MenuOpen() {
		t.Fatal("clicking New Terminal should close menu")
	}
	if m.activePanel() == nil {
		t.Fatal("clicking New Terminal did not switch to a PTY tab")
	}

	// 7. On the PTY tab, clicking [≡ Menu] opens the menu and includes Copy Mode.
	mx = menuButtonX(t, m)
	m.Update(tea.MouseClickMsg(tea.Mouse{X: mx + 1, Y: 0, Button: tea.MouseLeft}))
	if !m.MenuOpen() {
		t.Fatal("clicking [≡ Menu] on PTY tab did not open menu")
	}
	if got := ansi.Strip(m.View().Content); !strings.Contains(got, "Copy Mode") {
		t.Fatalf("PTY tab menu missing Copy Mode:\n%s", got)
	}

	// 8. Switch back to agent 1 via menu and rename it.
	var switchAgentHit *menuHitRect
	items = m.menuItems()
	for _, h := range m.menuHits {
		if items[h.index].kind == menuItemSwitchTab && items[h.index].tabID == "agent-1" {
			cp := h
			switchAgentHit = &cp
			break
		}
	}
	if switchAgentHit == nil {
		t.Fatal("menu missing Switch: agent 1 hit rect")
	}
	m.Update(tea.MouseClickMsg(tea.Mouse{X: switchAgentHit.startX + 1, Y: switchAgentHit.row, Button: tea.MouseLeft}))
	if m.activeID != "agent-1" {
		t.Fatalf("activeID = %q, want agent-1", m.activeID)
	}
	m.Update(tea.KeyPressMsg(tea.Key{Code: tea.KeyF10}))
	if !m.MenuOpen() {
		t.Fatal("F10 did not open menu on hosted tab")
	}
	_ = m.View()
	var renameHit *menuHitRect
	items = m.menuItems()
	for _, h := range m.menuHits {
		if items[h.index].kind == menuItemRename {
			cp := h
			renameHit = &cp
			break
		}
	}
	if renameHit == nil {
		t.Fatal("menu missing Rename Session hit rect")
	}
	m.Update(tea.MouseClickMsg(tea.Mouse{X: renameHit.startX + 1, Y: renameHit.row, Button: tea.MouseLeft}))
	for range "agent 1" {
		m.Update(tea.KeyPressMsg(tea.Key{Code: tea.KeyBackspace}))
	}
	for _, r := range "planner" {
		m.Update(tea.KeyPressMsg(tea.Key{Code: r, Text: string(r)}))
	}
	m.Update(tea.KeyPressMsg(tea.Key{Code: tea.KeyEnter}))
	if m.MenuOpen() {
		t.Fatal("Enter after rename did not close menu")
	}
	if top := ansi.Strip(m.chromeLine()); !strings.Contains(top, "1:planner") {
		t.Fatalf("chrome did not reflect renamed hosted tab: %q", top)
	}
}

func TestProxyControllerModesAndLazyStart(t *testing.T) {
	starts := 0
	cleaned := false
	starter := func() (string, func(), error) {
		starts++
		return "http://127.0.0.1:55555", func() { cleaned = true }, nil
	}

	// 1. Default mode starts immediately and injects both env vars.
	p := NewProxyControllerWithStarter(false, "", starter)
	if starts != 1 || !p.AutoInject() {
		t.Fatalf("default proxy starts=%d auto=%v, want 1/true", starts, p.AutoInject())
	}
	env := strings.Join(p.ShellEnv(), "\n")
	if !strings.Contains(env, "CLOUD_CODE_URL=http://127.0.0.1:55555") || !strings.Contains(env, agyproxy.EnvTerminalProxy+"=http://127.0.0.1:55555") {
		t.Fatalf("unexpected ShellEnv: %q", env)
	}
	p.Close()
	if !cleaned {
		t.Fatal("Close did not invoke cleanup")
	}

	// 2. --no-proxy skips startup until toggled ON.
	starts = 0
	noProxy := NewProxyControllerWithStarter(true, "", starter)
	if starts != 0 || noProxy.AutoInject() || len(noProxy.ShellEnv()) != 0 {
		t.Fatalf("--no-proxy started eagerly: starts=%d auto=%v env=%v", starts, noProxy.AutoInject(), noProxy.ShellEnv())
	}
	if err := noProxy.Toggle(); err != nil {
		t.Fatalf("Toggle ON: %v", err)
	}
	if starts != 1 || !noProxy.AutoInject() {
		t.Fatalf("Toggle ON did not lazily start proxy: starts=%d auto=%v", starts, noProxy.AutoInject())
	}
	noProxy.Close()

	// 3. External CLOUD_CODE_URL is preserved unless explicitly toggled ON.
	starts = 0
	ext := NewProxyControllerWithStarter(false, "http://127.0.0.1:9999", starter)
	if starts != 0 || ext.AutoInject() || !strings.Contains(ext.StatusLine(), "external") {
		t.Fatalf("external CLOUD_CODE_URL was overridden: starts=%d auto=%v status=%q", starts, ext.AutoInject(), ext.StatusLine())
	}
	ext.Close()
}

func TestLocalBackend_EmbeddedProxyEnvInRealPTY(t *testing.T) {
	dir := t.TempDir()
	lb := NewLocalBackend(dir)
	opts := Options{
		Cwd:      dir,
		ExtraEnv: []string{"PIGASUS_TERMINAL_SOCKET=/tmp/test-proxy.sock"},
	}
	ConfigureProxy(&opts, lb)
	if opts.Proxy == nil || !opts.Proxy.AutoInject() {
		t.Fatalf("ConfigureProxy did not enable embedded proxy: %+v", opts.Proxy)
	}
	wantURL := opts.Proxy.URL()

	m := NewModel(lb, opts)
	info, err := m.CreateInitialSession()
	if err != nil {
		t.Fatalf("CreateInitialSession: %v", err)
	}
	defer m.CloseAll()

	msgCh := make(chan tea.Msg, 128)
	m.sendMsg = func(msg tea.Msg) {
		msgCh <- msg
	}
	if cmd := m.Init(); cmd != nil {
		cmd()
	}
	m.Update(tea.WindowSizeMsg{Width: 100, Height: 24})

	cmdStr := "printf 'CC=%s|TP=%s|SK=%s\\n' \"$CLOUD_CODE_URL\" \"$PIGASUS_TERMINAL_PROXY\" \"$PIGASUS_TERMINAL_SOCKET\"; exit\r"
	if err := lb.Write(info.TerminalID, []byte(cmdStr)); err != nil {
		t.Fatalf("Write: %v", err)
	}

	deadline := time.After(5 * time.Second)
	var outBuf strings.Builder
	sawExit := false
	for !sawExit {
		select {
		case msg := <-msgCh:
			m.Update(msg)
			if out, ok := msg.(termOutputMsg); ok {
				outBuf.Write(out.Data)
			}
			if _, ok := msg.(termExitMsg); ok {
				sawExit = true
			}
		case <-deadline:
			t.Fatalf("timed out waiting for PTY output (got %q)", outBuf.String())
		}
	}
	wantLine := "CC=" + wantURL + "|TP=" + wantURL + "|SK=/tmp/test-proxy.sock"
	if !strings.Contains(outBuf.String(), wantLine) {
		t.Fatalf("PTY env output missing %q:\n%s", wantLine, outBuf.String())
	}
}
