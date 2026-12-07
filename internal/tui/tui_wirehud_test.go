package tui

import (
	"flag"
	"strings"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"
	"github.com/justwasm/pigasus/internal/cli"
	"github.com/justwasm/pigasus/internal/infra/livevoice"
	"github.com/justwasm/pigasus/internal/ui/views/wirehud"
	"github.com/justwasm/pigasus/internal/ui/voicebridge"
	voicebackend "github.com/justwasm/pigasus/internal/voice"
)

func TestRootModel_WireHUD_SlashCommandAndKeyToggle(t *testing.T) {
	ws := t.TempDir()
	fs := flag.NewFlagSet("test", flag.ContinueOnError)
	m := newRootModel(nil, "user@test", "gemini-2.5-pro", "tier1", ws, false)
	setupTUIToolsAndPolicy(m, fs)
	m.viewport.width = 100
	m.viewport.height = 30

	if m.overlays.wireHUD == nil {
		t.Fatal("expected wireHUD to be initialized")
	}
	if m.overlays.wireHUD.IsVisible() {
		t.Fatal("expected wireHUD to be initially hidden")
	}

	// 1. Toggle via /wire
	handled, _ := m.handleSlashCommand("/wire")
	if !handled {
		t.Fatal("expected /wire to be handled")
	}
	if !m.overlays.wireHUD.IsVisible() {
		t.Fatal("expected wireHUD to become visible after /wire")
	}

	// Toggle off via /wire off
	handled, _ = m.handleSlashCommand("/wire off")
	if !handled || m.overlays.wireHUD.IsVisible() {
		t.Fatal("expected wireHUD to become hidden after /wire off")
	}

	// 2. Toggle via Alt+W key shortcut
	keyAltW := tea.Key{Code: 'w', Mod: tea.ModAlt}
	m.updateKeyMsg(tea.KeyPressMsg(keyAltW))
	if !m.overlays.wireHUD.IsVisible() {
		t.Fatal("expected wireHUD to become visible after Alt+W")
	}

	// 3. Verify View() renders HUD on screen
	m.overlays.wireHUD.UpdateMetrics(wirehud.Metrics{
		Protocol:     "CloudCode/Live",
		Status:       "STREAMING",
		RTT:          25 * time.Millisecond,
		TTFT:         95 * time.Millisecond,
		SentPkts:     8,
		SentBytes:    2048,
		RecvPkts:     34,
		RecvBytes:    8192,
		TokensPerSec: 35.0,
	})

	view := m.View()
	rawContent := view.Content
	clean := ansi.Strip(rawContent)

	if !strings.Contains(clean, "WIRE DIAGNOSTICS") {
		t.Fatalf("expected rendered viewport content to include 'WIRE DIAGNOSTICS', got:\n%s", clean)
	}
	if !strings.Contains(clean, "CloudCode/Live") {
		t.Fatalf("expected rendered viewport content to include protocol 'CloudCode/Live', got:\n%s", clean)
	}
	if !strings.Contains(clean, "TTFT: 95ms") {
		t.Fatalf("expected rendered viewport content to include 'TTFT: 95ms', got:\n%s", clean)
	}
}

func TestRootModel_WireHUD_DebugWireFlag(t *testing.T) {
	fs := cli.NewFlagSet("pigasus", append(cli.StandardFlags(), cli.ExtraFlags()...))
	if err := fs.Parse([]string{"--debug-wire"}); err != nil {
		t.Fatalf("fs.Parse failed: %v", err)
	}
	m, cancel := initTUIRootModel(fs, nil, "gemini-2.5-pro", "", false)
	defer cancel()

	if m.overlays.wireHUD == nil || !m.overlays.wireHUD.IsVisible() {
		t.Fatal("expected --debug-wire to auto-enable wireHUD on startup")
	}
}

func TestRootModel_WireHUD_VoiceTelemetryRendered(t *testing.T) {
	ws := t.TempDir()
	fs := flag.NewFlagSet("test", flag.ContinueOnError)
	m := newRootModel(nil, "user@test", "gemini-2.5-pro", "tier1", ws, false)
	setupTUIToolsAndPolicy(m, fs)
	m.viewport.width = 110
	m.viewport.height = 32

	mockBackend := voicebackend.NewMockLiveBackend()
	mockBackend.SetCustomEvents([]*voicebackend.LiveServerEvent{
		{
			Audio:           make([]byte, 1600),
			VoiceTranscript: "Hello from voice wire",
			TurnComplete:    true,
		},
	})
	m.audio.bridge = voicebridge.New(m.voicePorts(), voicebridge.Config{
		Env: func() voicebridge.Env { return voicebridge.Env{MockVoice: true} },
		ResolveBackend: func(livevoice.Options) (voicebackend.LiveBackend, error) {
			return mockBackend, nil
		},
	})
	if err := m.StartLiveVoice(); err != nil {
		t.Fatalf("StartLiveVoice failed: %v", err)
	}
	defer m.StopLiveVoice()
	sess := m.LiveSession().(*voicebackend.NativeLiveSession)

	deadline := time.Now().Add(1 * time.Second)
	for time.Now().Before(deadline) {
		st := sess.WireStats()
		if st.AudioRecvChunks > 0 && st.TurnsCompleted > 0 {
			break
		}
		time.Sleep(10 * time.Millisecond)
	}

	stats := sess.WireStats()
	if stats.AudioRecvChunks != 1 || stats.AudioRecvBytes != 1600 || stats.TurnsCompleted != 1 {
		t.Fatalf("voice receive events not observed: %+v", stats)
	}
	m.overlays.wireHUD.SetVisible(true)

	clean := ansi.Strip(m.View().Content)
	for _, want := range []string{"WIRE DIAGNOSTICS", "Voice:", "Voice Tx:", "Voice Rx:", "1 ch (1.6 KB)", "Voice Lat:"} {
		if !strings.Contains(clean, want) {
			t.Fatalf("expected rendered TUI view to contain %q, got:\n%s", want, clean)
		}
	}
	if err := m.StopLiveVoice(); err != nil {
		t.Fatalf("StopLiveVoice failed: %v", err)
	}
	if clean := ansi.Strip(m.View().Content); strings.Contains(clean, "Voice Rx:") {
		t.Fatalf("stopped session left stale voice telemetry:\n%s", clean)
	}
}
