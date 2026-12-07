package tui

import (
	"fmt"
	"io"
	"os"
	"sync"
	"sync/atomic"

	tea "charm.land/bubbletea/v2"

	"github.com/justwasm/pigasus/internal/cli"
	"github.com/justwasm/pigasus/internal/core/backend"
	"github.com/justwasm/pigasus/internal/core/cliflags"
)

// EmbeddedOptions configures one TUI hosted inside another program.
//
// It is the same session the CLI starts, minus the terminal it would own: the
// host supplies the size, the message loop and the teardown. That is what lets
// `pigasus terminal` show a real pigasus session in a tab instead of a
// reimplementation of one.
type EmbeddedOptions struct {
	// Workspace is the directory the session runs in. It must already be
	// trusted; the caller owns the trust gate.
	Workspace string
	// ConversationID selects a conversation to restore in this session.
	ConversationID string
	// Model is the model name; empty means the configured default.
	Model string
	// Backend serves the turns. Nil lets the session pick the configured
	// backend for Model.
	Backend backend.Client
	// Args are the CLI arguments the session should behave as if it had been
	// started with. Nil is the same as an interactive start.
	Args []string
	// Out is where the session writes anything it prints outside the frame.
	// Nil discards it.
	Out io.Writer
}

// EmbeddedModel is a TUI session hosted by another model.
type EmbeddedModel struct {
	*RootModel
	// Send delivers a message into the host's loop. The hosted session's turn
	// goroutines use it instead of a *tea.Program they do not own.
	Send func(tea.Msg)
	// Release tears down what the session acquired. Hosts should call Close
	// when the tab closes so subsequent sends are also discarded.
	Release   func()
	closeOnce sync.Once
	closed    atomic.Bool
	sender    atomic.Pointer[embeddedSender]
}

// embeddedSender lets teardown detach a sink without racing in-flight sends.
type embeddedSender struct {
	send func(tea.Msg)
}

// NewEmbeddedModel builds a TUI session that runs inside the caller's program.
//
// The construction order mirrors the standalone CLI: the same root model, the
// same tools and policy, the same conversation seeding. Any divergence here
// would make a hosted tab behave unlike the CLI, which is the whole point of
// hosting it rather than reimplementing it.
func NewEmbeddedModel(opts EmbeddedOptions) (*EmbeddedModel, error) {
	cwd := opts.Workspace
	if cwd == "" {
		var err error
		if cwd, err = os.Getwd(); err != nil {
			return nil, fmt.Errorf("embedded session: %w", err)
		}
	}
	args := append([]string(nil), opts.Args...)
	if opts.ConversationID != "" {
		args = append(args, "--conversation", opts.ConversationID)
	}
	if args == nil {
		args = []string{}
	}
	// The same flag set the CLI parses for an interactive start, so a hosted
	// tab sees the same defaults for every option.
	fs := cli.NewFlagSet("pigasus", append(cli.StandardFlags(), cli.ExtraFlags()...))
	fs.SetOutput(io.Discard)
	if err := fs.Parse(args); err != nil {
		return nil, fmt.Errorf("embedded session: %w", err)
	}

	applySessionFlags(fs)
	modelName := opts.Model
	if modelName == "" {
		modelName = cliflags.StringValue(fs, "model")
	}
	be := opts.Backend
	unavailable := ""
	if be == nil {
		modelName, unavailable, _, be = resolveTUIModelAndBackend(fs)
	}
	// A hosted tab has a bounded viewport even though its parent owns the
	// terminal. Inline scrollback belongs to that parent, not to this session.
	m, watchCancel := initTUIRootModel(fs, be, modelName, unavailable, true)
	m.viewport.hosted = true
	setupTUIToolsAndPolicy(m, fs)
	setupTUIConversation(m, fs, cwd)

	embedded := &EmbeddedModel{RootModel: m}
	embedded.Release = sync.OnceFunc(func() {
		embedded.closed.Store(true)
		embedded.sender.Store(nil)
		m.releaseEmbedded()
		watchCancel()
	})
	return embedded, nil
}

// releaseEmbedded stops the hosted session without killing independent background tasks.
func (m *RootModel) releaseEmbedded() {
	m.turn.CancelTurn()
	m.permissionPrompts().Close()
	m.remote.StopControl()
	m.tasks.reg.SetNotifier(nil)
	if m.agents.registry != nil {
		m.agents.registry.SetNotify(nil)
	}
	if m.tasks.ctrl != nil {
		m.tasks.ctrl.SetOnChange(nil)
		m.tasks.ctrl.Close()
	}
	if m.tasks.cancel != nil {
		m.tasks.cancel()
		m.tasks.cancel = nil
	}
	m.tasks.subscribed = false
	m.askQuestion.Cancel()
	if m.audio.Surface != nil {
		m.audio.Surface.Discard()
	} else if m.audio.bridge != nil {
		m.audio.bridge.CancelDictation()
	}
	if m.audio.bridge != nil {
		m.audio.bridge.CancelThinker("")
		_ = m.audio.bridge.StopLive()
	}
	m.CloseAllTerminals()
	engine, mesh := m.turn.Engine(), m.remote.mesh
	m.remote.mesh = nil
	m.remote.termService = nil
	// Close may wait for a turn that is delivering into this very UI loop.
	// Detach on the UI thread, then reap transports without blocking it.
	go func() {
		if engine != nil && (mesh == nil || engine != mesh.engine) {
			if err := engine.Close(); err != nil {
				tuiSilenceLogger.Printf("[embedded] engine close: %v", err)
			}
		}
		mesh.close()
	}()
	if w := m.session.writer; w != nil {
		w.Close()
	}
	if m.viewport.releasePluginWatcher != nil {
		m.viewport.releasePluginWatcher()
		m.viewport.releasePluginWatcher = nil
	}
	m.viewport.pluginWatcher = nil
}

// SetSend makes send the sink for messages the session's turn goroutines
// produce. The host owns the loop, so it must supply the sink before the first
// turn starts; calling it again with a newer sink replaces the old one.
func (e *EmbeddedModel) SetSend(send func(tea.Msg)) {
	if e == nil || e.RootModel == nil || e.closed.Load() {
		return
	}
	if send == nil {
		e.sender.Store(nil)
	} else {
		e.sender.Store(&embeddedSender{send: send})
	}
	e.Send = e.sendToHost
	if send == nil {
		e.RootModel.turn.SetSend(nil)
	} else {
		e.RootModel.turn.SetSend(e.Send)
	}
}

// sendToHost drops messages after the hosted session has been released.
func (e *EmbeddedModel) sendToHost(msg tea.Msg) {
	if target := e.sender.Load(); target != nil && !e.closed.Load() {
		target.send(msg)
	}
}

// Close releases the session's resources. It is safe to call more than once.
func (e *EmbeddedModel) Close() {
	if e == nil {
		return
	}
	e.closeOnce.Do(func() {
		e.closed.Store(true)
		e.sender.Store(nil)
		if e.Release != nil {
			e.Release()
		}
	})
}
