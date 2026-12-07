// oto_player.go — the cgo sound-card player used by the live voice session.
//
// The android exception is the one platform where oto's driver needs cgo: its
// android backend drives Oboe through `internal/oboe`, whose symbols only exist
// with cgo enabled. The release matrix cross-compiles every GOOS with
// CGO_ENABLED=0, so an unguarded import broke the android leg of release builds
// (undefined: oboe.Play). oto_player_android.go reports an unsupported device
// for exactly that pair — android without cgo — and leaves the cgo (gomobile)
// build on the real driver.
//
//go:build !android || cgo

package voice

import (
	"errors"
	"fmt"
	"io"
	"sync"
	"time"

	"github.com/ebitengine/oto/v3"
)

// otoPlayback is the driver surface needed by the streaming speaker.
type otoPlayback interface {
	Play()
	IsPlaying() bool
	Reset()
	PauseAndStopReading()
	SetVolume(float64)
	Err() error
	Close() error
}

// otoContext exposes driver health and creates independently owned players.
type otoContext interface {
	NewPlayer(io.Reader) otoPlayback
	Err() error
}

// otoDriverContext adapts Oto's concrete player return type.
type otoDriverContext struct{ *oto.Context }

// NewPlayer creates a driver-backed streaming player.
func (c otoDriverContext) NewPlayer(r io.Reader) otoPlayback {
	return c.Context.NewPlayer(r)
}

// otoContextCache retains the single context Oto permits, even before it is ready.
type otoContextCache struct {
	mu         sync.Mutex
	context    otoContext
	ready      <-chan struct{}
	err        error
	started    bool
	sampleRate int
	channels   int
	create     func(int, int) (otoContext, <-chan struct{}, error)
	timeout    time.Duration
}

var globalOtoContext = otoContextCache{create: createOtoContext, timeout: 2 * time.Second}

// createOtoContext initializes the hardware driver without waiting for readiness.
func createOtoContext(sampleRate, channels int) (otoContext, <-chan struct{}, error) {
	ctx, ready, err := oto.NewContext(&oto.NewContextOptions{
		SampleRate:   sampleRate,
		ChannelCount: channels,
		Format:       oto.FormatSignedInt16LE,
		BufferSize:   40 * time.Millisecond,
	})
	if err != nil {
		return nil, nil, err
	}
	return otoDriverContext{ctx}, ready, nil
}

// get waits for the cached driver and rejects incompatible or failed contexts.
func (c *otoContextCache) get(sampleRate, channels int) (otoContext, error) {
	c.mu.Lock()
	defer c.mu.Unlock()

	if !c.started {
		c.started = true
		c.sampleRate, c.channels = sampleRate, channels
		c.context, c.ready, c.err = c.create(sampleRate, channels)
		if c.err != nil {
			c.err = fmt.Errorf("oto: initialize speaker context: %w", c.err)
		}
	}
	if c.err != nil {
		return nil, c.err
	}
	if c.sampleRate != sampleRate || c.channels != channels {
		return nil, fmt.Errorf("oto: speaker context uses %d Hz/%d channels, requested %d Hz/%d channels",
			c.sampleRate, c.channels, sampleRate, channels)
	}

	select {
	case <-c.ready:
	default:
		timer := time.NewTimer(c.timeout)
		defer timer.Stop()
		select {
		case <-c.ready:
		case <-timer.C:
			return nil, fmt.Errorf("oto: speaker context not ready after %s", c.timeout)
		}
	}
	if err := c.context.Err(); err != nil {
		return nil, fmt.Errorf("oto: speaker context failed: %w", err)
	}
	return c.context, nil
}

// OtoPlayer provides low-latency, real-time PCM audio playback to speakers.
type OtoPlayer struct {
	mu     sync.Mutex
	stream *audioBuffer
	otoCtx otoContext
	player otoPlayback
	closed bool
	volume float64
}

// NewOtoPlayer creates a signed 16-bit PCM speaker player (default 24kHz mono).
func NewOtoPlayer(sampleRate int, channels int) (*OtoPlayer, error) {
	return newOtoPlayer(sampleRate, channels, &globalOtoContext)
}

// newOtoPlayer allows isolated driver contexts without touching process-global Oto state.
func newOtoPlayer(sampleRate, channels int, contexts *otoContextCache) (*OtoPlayer, error) {
	if sampleRate <= 0 {
		sampleRate = 24000
	}
	if channels <= 0 {
		channels = 1
	}

	ctx, err := contexts.get(sampleRate, channels)
	if err != nil {
		return nil, err
	}
	stream := newAudioBuffer()
	p := &OtoPlayer{stream: stream, otoCtx: ctx, player: ctx.NewPlayer(stream), volume: 1.0}
	p.player.SetVolume(p.volume)
	p.player.Play()
	if err := p.playbackError(); err != nil {
		_ = p.Close()
		return nil, err
	}
	return p, nil
}

// playbackError checks fatal driver errors before accepting more queued audio.
func (p *OtoPlayer) playbackError() error {
	if p.closed || p.stream == nil || p.player == nil || p.otoCtx == nil {
		return io.ErrClosedPipe
	}
	if err := p.otoCtx.Err(); err != nil {
		return fmt.Errorf("oto: speaker context failed: %w", err)
	}
	if err := p.player.Err(); err != nil {
		return fmt.Errorf("oto: speaker playback failed: %w", err)
	}
	return nil
}

// Write enqueues PCM samples, returning device failures instead of discarding audio.
func (p *OtoPlayer) Write(pcm []byte) (int, error) {
	p.mu.Lock()
	defer p.mu.Unlock()

	if err := p.playbackError(); err != nil {
		return 0, err
	}
	n, err := p.stream.Write(pcm)
	if err != nil {
		return n, err
	}
	if !p.player.IsPlaying() {
		p.player.Play()
	}
	return n, p.playbackError()
}

// Clear flushes the queued audio and resets the player hardware buffer immediately (Barge-in).
func (p *OtoPlayer) Clear() {
	p.mu.Lock()
	defer p.mu.Unlock()

	if p.stream != nil {
		p.stream.Clear()
	}
	if p.player != nil {
		p.player.Reset()
	}
}

// Flush releases the pre-buffering gate so that any buffered audio immediately plays to completion.
func (p *OtoPlayer) Flush() {
	p.mu.Lock()
	defer p.mu.Unlock()

	if p.stream != nil {
		p.stream.Flush()
	}
}

// Buffered returns the number of unplayed audio bytes currently queued in the stream.
func (p *OtoPlayer) Buffered() int {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.stream != nil {
		return p.stream.Buffered()
	}
	return 0
}

// IsPlaying reports whether the player is currently outputting sound or has audio queued.
func (p *OtoPlayer) IsPlaying() bool {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.closed || p.player == nil {
		return false
	}
	if p.stream != nil && p.stream.Buffered() > 0 {
		return true
	}
	return p.player.IsPlaying()
}

// SetVolume adjusts the playback volume (0.0 to 1.0).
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
	if p.player != nil {
		p.player.SetVolume(vol)
	}
}

// Volume returns the current volume level.
func (p *OtoPlayer) Volume() float64 {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.volume
}

// Close terminates audio playback and releases driver resources.
func (p *OtoPlayer) Close() error {
	p.mu.Lock()
	defer p.mu.Unlock()

	if p.closed {
		return nil
	}
	p.closed = true
	// Oto Player.Close is a no-op; explicitly stop reads before closing the source.
	if p.player != nil {
		p.player.PauseAndStopReading()
	}
	var errs []error
	if p.stream != nil {
		if err := p.stream.Close(); err != nil {
			errs = append(errs, err)
		}
	}
	if p.player != nil {
		if err := p.player.Close(); err != nil {
			errs = append(errs, err)
		}
	}
	if len(errs) > 0 {
		return errors.Join(errs...)
	}
	return nil
}
