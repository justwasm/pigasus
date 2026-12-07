package voicebridge

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/justwasm/pigasus/internal/infra/livevoice"
	voicebackend "github.com/justwasm/pigasus/internal/voice"
)

// liveLifecycle captures each handler and session created by the real start path.
type liveLifecycle struct {
	*scenario
	handlers []*BridgeHandler
	sessions []*fakeSession
}

// newLiveLifecycle creates distinct live sessions for successive starts.
func newLiveLifecycle(t *testing.T) *liveLifecycle {
	t.Helper()
	lc := &liveLifecycle{scenario: newScenario(t)}
	lc.bridge.config.NewLiveSession = func(_ voicebackend.LiveBackend, handler voicebackend.NativeLiveHandler) LiveSession {
		sess := &fakeSession{}
		lc.handlers = append(lc.handlers, handler.(*BridgeHandler))
		lc.sessions = append(lc.sessions, sess)
		return sess
	}
	t.Cleanup(func() { _ = lc.bridge.StopLive() })
	return lc
}

// start establishes the next session and returns its actual callback handler.
func (lc *liveLifecycle) start(t *testing.T) *BridgeHandler {
	t.Helper()
	if err := lc.bridge.StartLive(context.Background()); err != nil {
		t.Fatal(err)
	}
	return lc.handlers[len(lc.handlers)-1]
}

func TestLiveCallbacksRejectSupersededGeneration(t *testing.T) {
	callbacks := []struct {
		name string
		call func(*BridgeHandler)
	}{
		{"interim", func(h *BridgeHandler) { h.OnUserSpeech("preview", true) }},
		{"user", func(h *BridgeHandler) { h.OnUserSpeech("utterance", false) }},
		{"agent", func(h *BridgeHandler) { h.OnAgentSpeech("reply") }},
		{"delta", func(h *BridgeHandler) { h.OnAgentSpeechDelta("chunk") }},
		{"interrupted", func(h *BridgeHandler) { h.OnInterrupted() }},
		{"handoff", func(h *BridgeHandler) { h.OnThinkerHandoff("old", "task") }},
		{"error", func(h *BridgeHandler) { h.OnError(errors.New("old failure")) }},
	}
	for _, callback := range callbacks {
		t.Run(callback.name, func(t *testing.T) {
			lc := newLiveLifecycle(t)
			old := lc.start(t)
			callback.call(old)
			if len(lc.sink.events) == 0 {
				t.Fatal("current callback was discarded")
			}
			lc.sink.events = nil
			if err := lc.bridge.StopLive(); err != nil {
				t.Fatal(err)
			}
			callback.call(old)
			old.OnClose()
			if len(lc.sink.events) != 0 || lc.bridge.Live() != nil {
				t.Fatalf("stopped callback mutated bridge: events=%v live=%v", lc.sink.events, lc.bridge.Live())
			}
			next := lc.start(t)
			callback.call(old)
			old.OnClose()
			if len(lc.sink.events) != 0 || lc.bridge.Live() != lc.sessions[1] || lc.session.router != LiveVoiceRouter(lc.sessions[1]) {
				t.Fatalf("old callback affected replacement: events=%v live=%v router=%v", lc.sink.events, lc.bridge.Live(), lc.session.router)
			}
			callback.call(next)
			if len(lc.sink.events) == 0 {
				t.Fatal("replacement callback was discarded")
			}
		})
	}
}

func TestLiveCloseCannotClearConnectingReplacement(t *testing.T) {
	lc := newLiveLifecycle(t)
	old := lc.start(t)
	late := &stalledLiveSession{entered: make(chan struct{}), release: make(chan struct{})}
	lc.bridge.config.NewLiveSession = func(voicebackend.LiveBackend, voicebackend.NativeLiveHandler) LiveSession { return late }
	done := make(chan error, 1)
	go func() { done <- lc.bridge.StartLive(context.Background()) }()
	select {
	case <-late.entered:
	case <-time.After(time.Second):
		t.Fatal("replacement did not begin connecting")
	}
	old.OnClose()
	old.OnError(errors.New("old failure"))
	old.OnAgentSpeech("old reply")
	old.OnThinkerHandoff("old", "old task")
	if len(lc.sink.events) != 0 || lc.bridge.Live() != nil || lc.session.router != nil || !lc.sessions[0].hungUp {
		t.Fatal("replacement kept its predecessor active or accepted old callbacks")
	}
	close(late.release)
	select {
	case err := <-done:
		if err != nil {
			t.Fatal(err)
		}
	case <-time.After(time.Second):
		t.Fatal("replacement did not finish connecting")
	}
	if lc.bridge.Live() != late || lc.session.router != LiveVoiceRouter(late) {
		t.Fatal("late close prevented replacement adoption")
	}
}

// failedStartSession returns a connection failure without adopting the session.
type failedStartSession struct{ fakeSession }

// Start reports a transport failure after the bridge has retired its predecessor.
func (s *failedStartSession) Start(context.Context, voicebackend.LiveSessionConfig) error {
	return errors.New("connection failed")
}

func TestLiveFailedReplacementDoesNotLeaveStaleActiveSession(t *testing.T) {
	for _, failure := range []string{"unavailable", "resolve", "start"} {
		t.Run(failure, func(t *testing.T) {
			lc := newLiveLifecycle(t)
			old := lc.start(t)
			switch failure {
			case "unavailable":
				lc.env.MockVoice = false
				lc.bridge.config.APIKey = func() string { return "" }
				lc.bridge.config.VoiceEndpoint = func() string { return "wss://default" }
				lc.bridge.config.DefaultVoiceEndpoint = func() string { return "wss://default" }
			case "resolve":
				lc.bridge.config.ResolveBackend = func(livevoice.Options) (voicebackend.LiveBackend, error) {
					return nil, errors.New("backend unavailable")
				}
			case "start":
				lc.bridge.config.NewLiveSession = func(voicebackend.LiveBackend, voicebackend.NativeLiveHandler) LiveSession {
					return &failedStartSession{}
				}
			}
			if err := lc.bridge.StartLive(context.Background()); err == nil {
				t.Fatal("replacement unexpectedly started")
			}
			old.OnAgentSpeech("stale reply")
			old.OnClose()
			if !lc.sessions[0].hungUp || lc.sessions[0].active || lc.bridge.Live() != nil || lc.session.router != nil || len(lc.sink.events) != 0 {
				t.Fatal("failed replacement left an active session with stale callbacks")
			}
		})
	}
}

func TestLiveSuccessfulReplacementRetiresPreviousSession(t *testing.T) {
	lc := newLiveLifecycle(t)
	lc.start(t)
	lc.start(t)
	if !lc.sessions[0].hungUp || lc.sessions[0].active || lc.bridge.Live() != lc.sessions[1] {
		t.Fatal("successful replacement kept its predecessor active")
	}
}

func TestLiveCloseDuringStartDoesNotAdoptClosedSession(t *testing.T) {
	lc := newLiveLifecycle(t)
	lc.bridge.config.NewLiveSession = func(_ voicebackend.LiveBackend, handler voicebackend.NativeLiveHandler) LiveSession {
		handler.OnClose()
		return lc.live
	}
	if err := lc.bridge.StartLive(context.Background()); !errors.Is(err, context.Canceled) {
		t.Fatalf("start error = %v, want cancellation", err)
	}
	if !lc.live.hungUp || lc.bridge.Live() != nil || lc.session.router != nil {
		t.Fatal("closed connecting session was adopted")
	}
}

// inactiveLiveSession simulates a transport that closes before Start returns.
type inactiveLiveSession struct {
	fakeSession
	handler voicebackend.NativeLiveHandler
}

// Start returns after the underlying session has already become inactive.
func (s *inactiveLiveSession) Start(context.Context, voicebackend.LiveSessionConfig) error {
	if s.handler != nil {
		s.handler.OnError(errors.New("speaker failed during start"))
	}
	return nil
}

func TestLiveStartDoesNotAdoptInactiveSession(t *testing.T) {
	for _, reportError := range []bool{false, true} {
		name := "inactive"
		if reportError {
			name = "error-during-start"
		}
		t.Run(name, func(t *testing.T) {
			lc := newLiveLifecycle(t)
			var pending []queuedLiveEvent
			lc.bridge.ports.Progress = queuedProgress{ProgressSink: lc.sink, pending: &pending}
			sess := &inactiveLiveSession{}
			lc.bridge.config.NewLiveSession = func(_ voicebackend.LiveBackend, handler voicebackend.NativeLiveHandler) LiveSession {
				if reportError {
					sess.handler = handler
				}
				return sess
			}
			if err := lc.bridge.StartLive(context.Background()); !errors.Is(err, context.Canceled) {
				t.Fatalf("start error = %v, want cancellation", err)
			}
			if !sess.hungUp || lc.bridge.Live() != nil || lc.session.router != nil {
				t.Fatal("inactive connecting session was adopted")
			}
			if !reportError {
				return
			}
			if len(pending) != 1 || !pending[0].isCurrent() {
				t.Fatal("startup failure invalidated its terminal error")
			}
			pending[0].apply()
			if got := strings.Join(lc.sink.events, "|"); got != "error:speaker failed during start" {
				t.Fatalf("startup events = %q", got)
			}
		})
	}
}

func TestLiveExternalHandlerSurvivesAdoption(t *testing.T) {
	for _, eager := range []bool{false, true} {
		name := "literal"
		if eager {
			name = "constructor"
		}
		t.Run(name, func(t *testing.T) {
			lc := newLiveLifecycle(t)
			old := lc.start(t)
			handler := &BridgeHandler{Bridge: lc.bridge}
			if eager {
				handler = lc.bridge.NewLiveHandler()
			}
			next := &fakeSession{active: true}
			lc.bridge.AdoptLive(next)
			handler.OnAgentSpeech("adopted reply")
			old.OnClose()
			if strings.Join(lc.sink.events, "|") != "agent:adopted reply" || lc.bridge.Live() != next {
				t.Fatalf("adoption lost handler or kept old close: events=%v live=%v", lc.sink.events, lc.bridge.Live())
			}
		})
	}
}

func TestLiveExternalHandlerCanReportBeforeInitialAdoption(t *testing.T) {
	lc := newLiveLifecycle(t)
	handler := &BridgeHandler{Bridge: lc.bridge}
	handler.OnAgentSpeech("before")
	lc.bridge.AdoptLive(lc.live)
	handler.OnAgentSpeech("after")
	if got := strings.Join(lc.sink.events, "|"); got != "agent:before|agent:after" {
		t.Fatalf("events = %q", got)
	}
}

func TestLiveOldThinkerCancelCannotReplyIntoReplacement(t *testing.T) {
	lc := newLiveLifecycle(t)
	old := lc.start(t)
	next := lc.start(t)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	lc.bridge.SetThinkerCancel("new", cancel)
	old.OnThinkerCancel("old")
	if ctx.Err() != nil || lc.sessions[1].stopped != 0 || len(lc.sink.events) != 0 {
		t.Fatal("old handler cancelled replacement thinker")
	}
	next.OnThinkerCancel("new")
	if ctx.Err() != context.Canceled || lc.sessions[1].stopped != 1 {
		t.Fatal("current handler did not cancel its thinker")
	}
}

// queuedLiveEvent retains the same validity predicate a host checks in Update.
type queuedLiveEvent struct {
	isCurrent func() bool
	apply     func()
}

// queuedProgress delegates unused events and defers selected events to a host queue.
type queuedProgress struct {
	ProgressSink
	pending   *[]queuedLiveEvent
	isCurrent func() bool
}

// ScopedLiveProgress verifies the scope is usable synchronously without liveMu.
func (s queuedProgress) ScopedLiveProgress(isCurrent func() bool) ProgressSink {
	isCurrent()
	s.isCurrent = isCurrent
	return s
}

// enqueue performs the queue-time check before retaining the Update-time predicate.
func (s queuedProgress) enqueue(apply func()) {
	if s.isCurrent() {
		*s.pending = append(*s.pending, queuedLiveEvent{isCurrent: s.isCurrent, apply: apply})
	}
}

// AgentSpeech queues a completed utterance for the host's update loop.
func (s queuedProgress) AgentSpeech(text string) {
	s.enqueue(func() { s.ProgressSink.AgentSpeech(text) })
}

// ThinkerHandoff queues a task for the host's update loop.
func (s queuedProgress) ThinkerHandoff(id, task string) {
	s.enqueue(func() { s.ProgressSink.ThinkerHandoff(id, task) })
}

// LiveError queues an error for the host's update loop.
func (s queuedProgress) LiveError(err error) {
	s.enqueue(func() { s.ProgressSink.LiveError(err) })
}

func TestLiveQueuedProgressRejectsSupersededGeneration(t *testing.T) {
	lc := newLiveLifecycle(t)
	var pending []queuedLiveEvent
	lc.bridge.ports.Progress = queuedProgress{ProgressSink: lc.sink, pending: &pending}
	old := lc.start(t)
	old.OnAgentSpeech("old reply")
	old.OnThinkerHandoff("old", "old task")
	old.OnError(errors.New("old failure"))
	if len(pending) != 3 {
		t.Fatalf("queued %d events, want 3", len(pending))
	}
	lc.start(t).OnAgentSpeech("new reply")
	old.OnAgentSpeech("late reply")
	for _, event := range pending {
		if event.isCurrent() {
			event.apply()
		}
	}
	if got := strings.Join(lc.sink.events, "|"); got != "agent:new reply" {
		t.Fatalf("applied events = %q, want only current reply", got)
	}
}

func TestLiveClosePreservesQueuedFinalSpeech(t *testing.T) {
	lc := newLiveLifecycle(t)
	var pending []queuedLiveEvent
	lc.bridge.ports.Progress = queuedProgress{ProgressSink: lc.sink, pending: &pending}
	handler := lc.start(t)
	handler.OnAgentSpeech("final reply")
	handler.OnClose()
	handler.OnAgentSpeech("after close")
	if len(pending) != 1 || !pending[0].isCurrent() {
		t.Fatal("close invalidated queued final speech or accepted late speech")
	}
	pending[0].apply()
	if got := strings.Join(lc.sink.events, "|"); got != "agent:final reply" || lc.bridge.Live() != nil || lc.session.router != nil {
		t.Fatalf("final events=%q live=%v router=%v", got, lc.bridge.Live(), lc.session.router)
	}
	lc.bridge.AdoptLive(&fakeSession{active: true})
	if pending[0].isCurrent() {
		t.Fatal("adoption after close retained the closed session's event scope")
	}
}
