package tui

import (
	"errors"
	"strings"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"
	"github.com/justwasm/pigasus/internal/infra/livevoice"
	"github.com/justwasm/pigasus/internal/ui/voicebridge"
	"github.com/justwasm/pigasus/internal/ui/voicetest"
	voicebackend "github.com/justwasm/pigasus/internal/voice"
)

// newMockLiveBridge keeps normal Live host wiring while replacing audio devices.
func newMockLiveBridge(t *testing.T, m *RootModel, cfg voicebridge.Config) *voicebridge.Model {
	t.Helper()
	newSession := voicetest.SessionFactory(t)
	cfg.NewLiveSession = func(backend voicebackend.LiveBackend, handler voicebackend.NativeLiveHandler) voicebridge.LiveSession {
		return newSession(backend, handler)
	}
	return voicebridge.New(m.voicePorts(), cfg)
}

// startMockLiveHost exercises the normal bridge startup rather than adoption.
func startMockLiveHost(t *testing.T) (*RootModel, *voicebackend.MockLiveBackend) {
	t.Helper()
	m := newRootModel(nil, "user@test", "model", "tier1", t.TempDir(), false)
	m.viewport.width, m.viewport.height = 110, 32
	backend := voicebackend.NewMockLiveBackend()
	m.audio.bridge = newMockLiveBridge(t, m, voicebridge.Config{
		Env: func() voicebridge.Env { return voicebridge.Env{MockVoice: true} },
		ResolveBackend: func(livevoice.Options) (voicebackend.LiveBackend, error) {
			return backend, nil
		},
	})
	if err := m.StartLiveVoice(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = m.StopLiveVoice() })
	return m, backend
}

func TestLiveStartup_TypedPromptReachesCurrentSession(t *testing.T) {
	m, backend := startMockLiveHost(t)
	cmd := m.startLiveVoiceTurn("Can you hear me?")
	batch, ok := cmd().(tea.BatchMsg)
	if !ok {
		t.Fatal("expected send and spinner commands")
	}
	for _, run := range batch {
		if run != nil {
			run()
		}
	}
	texts := backend.LastSession().InjectedTexts()
	if len(texts) != 1 || texts[0] != "Can you hear me?" {
		t.Fatalf("typed prompt was not sent to the started session: %q", texts)
	}
}

func TestLiveStartup_ThinkerAnswerReachesCurrentSession(t *testing.T) {
	m, backend := startMockLiveHost(t)
	m.turn.SetEngine(&mockVoiceThinkerEngine{answer: "The task is complete."})
	done := make(chan tea.Msg, 16)
	m.turn.SetSend(func(msg tea.Msg) { done <- msg })
	m.handleVoiceThinkerHandoff("call-1", "Check the task", nil)
	timeout := time.After(3 * time.Second)
	for {
		select {
		case msg := <-done:
			if _, ok := msg.(voiceThinkerDoneMsg); !ok {
				continue
			}
			answers := backend.LastSession().InAnswers()
			if len(answers) != 1 || answers[0] != "The task is complete." {
				t.Fatalf("thinker answer was not sent to the started session: %q", answers)
			}
			if _, ok := backend.LastSession().ToolResponses()["call-1"]; !ok {
				t.Fatal("handoff was not completed on the started session")
			}
			return
		case <-timeout:
			t.Fatal("thinker did not complete")
		}
	}
}

func TestLiveError_QueuedToOwningUpdateLoop(t *testing.T) {
	m, _ := startMockLiveHost(t)
	sess := m.LiveSession()
	t.Cleanup(func() { _ = sess.HangUp() })
	queued := make(chan tea.Msg, 16)
	m.turn.SetSend(func(msg tea.Msg) { queued <- msg })
	before := len(m.conversation.response)
	voiceProgressSink{m: m}.LiveError(errors.New("speaker write failed"))
	if len(m.conversation.response) != before || m.LiveSession() == nil {
		t.Fatal("receiver callback mutated host state before Update")
	}
	msg := <-queued
	if _, ok := msg.(voiceLiveErrorMsg); !ok {
		t.Fatalf("expected an owned live error message, got %T", msg)
	}
	if err := sess.HangUp(); err != nil {
		t.Fatal(err)
	}
	m.Update(msg)
	if m.LiveSession() != nil {
		t.Fatal("failed live session was not cleared by Update")
	}
	if view := ansi.Strip(m.View().Content); !strings.Contains(view, "speaker write failed") {
		t.Fatalf("playback failure is not visible in the rendered transcript:\n%s", view)
	}
}

func TestLiveError_LateFailureKeepsActiveReplacement(t *testing.T) {
	m, _ := startMockLiveHost(t)
	old := m.LiveSession()
	if err := old.HangUp(); err != nil {
		t.Fatal(err)
	}
	if err := m.StartLiveVoice(); err != nil {
		t.Fatal(err)
	}
	replacement := m.LiveSession()
	m.audio.thinking = true
	m.conversation.streaming = true
	m.Update(voiceLiveErrorMsg{err: errors.New("old speaker failed")})
	if m.LiveSession() != replacement || !replacement.IsActive() || !m.audio.thinking || !m.conversation.streaming {
		t.Fatal("delayed failure cleared the replacement session or turn")
	}
}

// TestLiveQueuedEventCannotPaintReplacement exercises the host's dispatch boundary.
func TestLiveQueuedEventCannotPaintReplacement(t *testing.T) {
	m := newRootModel(nil, "user@test", "model", "tier1", t.TempDir(), false)
	m.viewport.width, m.viewport.height = 110, 32
	queued := make(chan tea.Msg, 2)
	m.turn.SetSend(func(msg tea.Msg) { queued <- msg })
	current := true
	sink := (voiceProgressSink{m: m}).ScopedLiveProgress(func() bool { return current })
	sink.AgentSpeechDelta("CURRENT-VOICE-REPLY")
	m.Update(<-queued)
	if frame := ansi.Strip(m.View().Content); !strings.Contains(frame, "CURRENT-VOICE-REPLY") {
		t.Fatalf("current voice event did not render:\n%s", frame)
	}
	sink.AgentSpeechDelta("STALE-VOICE-REPLY")
	current = false
	m.Update(<-queued)
	if frame := ansi.Strip(m.View().Content); strings.Contains(frame, "STALE-VOICE-REPLY") || !strings.Contains(frame, "CURRENT-VOICE-REPLY") {
		t.Fatalf("stale voice event changed the transcript:\n%s", frame)
	}
}
