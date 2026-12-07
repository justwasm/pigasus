// Package voicetest provides hardware-free audio for Live UI tests.
package voicetest

import (
	"testing"

	"github.com/justwasm/pigasus/internal/voice"
)

// SessionFactory isolates Live sessions from local and remote audio devices.
func SessionFactory(t *testing.T) func(voice.LiveBackend, voice.NativeLiveHandler) *voice.NativeLiveSession {
	t.Helper()
	for _, key := range []string{"ANTIGRAVITY_MIC", "OPENAGY_MIC", "PIGASUS_MIC"} {
		t.Setenv(key, "")
	}
	return func(backend voice.LiveBackend, handler voice.NativeLiveHandler) *voice.NativeLiveSession {
		return voice.NewNativeLiveSessionWithConfig(backend, handler, voice.NativeLiveSessionConfig{
			NewSpeaker: func(int, int) (voice.LiveSpeaker, error) { return discardSpeaker{}, nil },
			NewCapture: func(int, func([]byte)) (voice.LiveMicrophone, error) { return &voice.AudioCapture{}, nil },
		})
	}
}

// discardSpeaker consumes PCM immediately, without opening an audio device.
type discardSpeaker struct{}

// Write acknowledges each frame without retaining it.
func (discardSpeaker) Write(pcm []byte) (int, error) { return len(pcm), nil }

// Flush is a no-op because no frames are queued.
func (discardSpeaker) Flush() {}

// Clear is a no-op because no frames are queued.
func (discardSpeaker) Clear() {}

// Buffered reports that frames are consumed immediately.
func (discardSpeaker) Buffered() int { return 0 }

// Close is a no-op because no device was opened.
func (discardSpeaker) Close() error { return nil }
