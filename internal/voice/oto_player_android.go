// oto_player_android.go — the speaker player for an android build without cgo.
//
// oto's android backend drives Oboe through `internal/oboe`, and those symbols
// (oboe.Play, oboe.Suspend, oboe.Resume) exist only with cgo. The release
// matrix cross-compiles every GOOS with CGO_ENABLED=0, so `go build ./cmd/...`
// for android/arm64 failed with `undefined: oboe.Play` the moment the live
// voice session gained a speaker.
//
// Speaker playback is unavailable in this variant. Construction and writes
// report that limitation explicitly rather than claiming silently discarded audio.
// The public surface remains identical to the driven player's.
//
//go:build android && !cgo

package voice

import (
	"errors"
	"sync"
)

var errAndroidSpeakerUnavailable = errors.New("oto: speaker playback requires cgo on android")

// OtoPlayer preserves the speaker API on cgo-free android builds.
type OtoPlayer struct {
	mu     sync.Mutex
	stream *audioBuffer
	volume float64
}

// NewOtoPlayer reports that this build cannot access the platform speaker backend.
func NewOtoPlayer(sampleRate int, channels int) (*OtoPlayer, error) {
	return nil, errAndroidSpeakerUnavailable
}

// Write rejects audio because this build has no speaker backend.
func (p *OtoPlayer) Write(pcm []byte) (int, error) {
	return 0, errAndroidSpeakerUnavailable
}

// Clear resets the buffer — a barge-in on a silent device still has to drop
// whatever the session had queued.
func (p *OtoPlayer) Clear() {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.stream != nil {
		p.stream.Clear()
	}
}

// Flush releases the pre-buffering gate.
func (p *OtoPlayer) Flush() {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.stream != nil {
		p.stream.Flush()
	}
}

// Buffered reports the queued bytes, which is always none here.
func (p *OtoPlayer) Buffered() int {
	p.mu.Lock()
	defer p.mu.Unlock()
	return 0
}

// IsPlaying reports whether audio is queued; a disabled player never is.
func (p *OtoPlayer) IsPlaying() bool {
	p.mu.Lock()
	defer p.mu.Unlock()
	return false
}

// SetVolume records the level so Volume round-trips, clamped the way the
// driven player clamps it.
func (p *OtoPlayer) SetVolume(vol float64) {
	p.mu.Lock()
	defer p.mu.Unlock()
	if vol < 0 {
		vol = 0
	}
	if vol > 1.0 {
		vol = 1.0
	}
	p.volume = vol
}

// Volume returns the recorded level.
func (p *OtoPlayer) Volume() float64 {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.volume
}

// Close releases the buffer.
func (p *OtoPlayer) Close() error {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.stream != nil {
		return p.stream.Close()
	}
	return nil
}
