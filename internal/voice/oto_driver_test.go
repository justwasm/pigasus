//go:build !android || cgo

package voice

import (
	"bytes"
	"errors"
	"io"
	"strings"
	"testing"
	"time"
)

// testOtoPlayback models driver state without reading from a physical device.
type testOtoPlayback struct {
	playing bool
	stopped bool
	err     error
	playErr error
	volume  float64
}

// Play resumes the test driver and may inject a start-time failure.
func (p *testOtoPlayback) Play() { p.playing = true; p.err = p.playErr }

// IsPlaying reports the simulated transport state.
func (p *testOtoPlayback) IsPlaying() bool { return p.playing }

// Reset models Oto's pause-and-clear operation.
func (p *testOtoPlayback) Reset() { p.playing = false }

// PauseAndStopReading records explicit source detachment.
func (p *testOtoPlayback) PauseAndStopReading() { p.playing = false; p.stopped = true }

// SetVolume stores the requested driver gain.
func (p *testOtoPlayback) SetVolume(v float64) { p.volume = v }

// Err reports an injected source failure.
func (p *testOtoPlayback) Err() error { return p.err }

// Close matches Oto's no-op Close contract.
func (p *testOtoPlayback) Close() error { return nil }

// testOtoContext owns independent test players and a mutable driver error.
type testOtoContext struct {
	err     error
	playErr error
	players []*testOtoPlayback
}

// NewPlayer creates an independent playback handle without a hardware reader.
func (c *testOtoContext) NewPlayer(io.Reader) otoPlayback {
	p := &testOtoPlayback{playErr: c.playErr}
	c.players = append(c.players, p)
	return p
}

// Err exposes a simulated context initialization or runtime error.
func (c *testOtoContext) Err() error { return c.err }

// testOtoContexts creates an isolated ready context and counts driver initialization.
func testOtoContexts(ctx *testOtoContext) (*otoContextCache, *int) {
	calls := new(int)
	ready := make(chan struct{})
	close(ready)
	cache := &otoContextCache{
		timeout: time.Second,
		create: func(int, int) (otoContext, <-chan struct{}, error) {
			(*calls)++
			return ctx, ready, nil
		},
	}
	return cache, calls
}

func TestOtoPlayer_InitializationErrors(t *testing.T) {
	wantErr := errors.New("audio driver unavailable")
	for _, stage := range []string{"create", "ready", "play"} {
		t.Run(stage, func(t *testing.T) {
			ctx := &testOtoContext{}
			cache, calls := testOtoContexts(ctx)
			switch stage {
			case "create":
				cache.create = func(int, int) (otoContext, <-chan struct{}, error) {
					(*calls)++
					return nil, nil, wantErr
				}
			case "ready":
				ctx.err = wantErr
			case "play":
				ctx.playErr = wantErr
			}
			for i := 0; i < 2; i++ {
				p, err := newOtoPlayer(24000, 1, cache)
				if p != nil || !errors.Is(err, wantErr) {
					t.Fatalf("constructor = (%v, %v), want nil player and driver error", p, err)
				}
			}
			if *calls != 1 {
				t.Fatalf("driver initialized %d times, want once", *calls)
			}
			for _, p := range ctx.players {
				if !p.stopped {
					t.Fatal("failed player was not stopped")
				}
			}
		})
	}
}

func TestOtoPlayer_TimeoutRetainsPendingContext(t *testing.T) {
	ctx := &testOtoContext{}
	ready := make(chan struct{})
	calls := 0
	cache := &otoContextCache{
		timeout: time.Millisecond,
		create: func(rate, channels int) (otoContext, <-chan struct{}, error) {
			calls++
			if rate != 24000 || channels != 1 {
				t.Fatalf("default format = %d/%d, want 24000/1", rate, channels)
			}
			return ctx, ready, nil
		},
	}
	p, err := newOtoPlayer(0, 0, cache)
	if p != nil || err == nil || !strings.Contains(err.Error(), "not ready") {
		t.Fatalf("constructor = (%v, %v), want explicit readiness timeout", p, err)
	}
	close(ready)
	p, err = newOtoPlayer(24000, 1, cache)
	if err != nil {
		t.Fatalf("pending context did not recover when ready: %v", err)
	}
	defer p.Close()
	if calls != 1 {
		t.Fatalf("timeout caused %d context creations, want one", calls)
	}
}

func TestOtoPlayer_MultipleInit(t *testing.T) {
	ctx := &testOtoContext{}
	cache, calls := testOtoContexts(ctx)
	for i := 0; i < 2; i++ {
		p, err := newOtoPlayer(24000, 1, cache)
		if err != nil {
			t.Fatal(err)
		}
		pcm := bytes.Repeat([]byte{0x42, 0x21}, 100)
		if n, err := p.Write(pcm); err != nil || n != len(pcm) {
			t.Fatalf("Write = (%d, %v), want (%d, nil)", n, err, len(pcm))
		}
		p.Flush()
		got := make([]byte, len(pcm))
		if n, err := p.stream.Read(got); err != nil || n != len(pcm) || !bytes.Equal(got, pcm) {
			t.Fatalf("queued PCM read = (%d, %v), bytes match=%v", n, err, bytes.Equal(got, pcm))
		}
		if err := p.Close(); err != nil {
			t.Fatal(err)
		}
		if !ctx.players[i].stopped {
			t.Fatal("Close did not explicitly detach the source")
		}
		if n, err := p.Write(pcm); n != 0 || !errors.Is(err, io.ErrClosedPipe) {
			t.Fatalf("Write after close = (%d, %v)", n, err)
		}
	}
	if *calls != 1 || len(ctx.players) != 2 {
		t.Fatalf("contexts=%d players=%d, want 1/2", *calls, len(ctx.players))
	}
}

func TestOtoPlayer_RejectsIncompatibleContextFormat(t *testing.T) {
	cache, _ := testOtoContexts(&testOtoContext{})
	p, err := newOtoPlayer(24000, 1, cache)
	if err != nil {
		t.Fatal(err)
	}
	defer p.Close()
	for _, format := range [][2]int{{16000, 1}, {24000, 2}} {
		p, err := newOtoPlayer(format[0], format[1], cache)
		if p != nil || err == nil || !strings.Contains(err.Error(), "requested") {
			t.Fatalf("incompatible format %v = (%v, %v)", format, p, err)
		}
	}
}

func TestOtoPlayer_WriteRejectsRuntimeFailures(t *testing.T) {
	wantErr := errors.New("output device lost")
	for _, stage := range []string{"context", "player"} {
		t.Run(stage, func(t *testing.T) {
			ctx := &testOtoContext{}
			cache, _ := testOtoContexts(ctx)
			p, err := newOtoPlayer(24000, 1, cache)
			if err != nil {
				t.Fatal(err)
			}
			defer p.Close()
			if stage == "context" {
				ctx.err = wantErr
			} else {
				ctx.players[0].err = wantErr
			}
			if n, err := p.Write([]byte{1, 2}); n != 0 || !errors.Is(err, wantErr) {
				t.Fatalf("Write = (%d, %v), want explicit output failure", n, err)
			}
			if p.Buffered() != 0 {
				t.Fatal("failed output queued audio as if playback were healthy")
			}
		})
	}
}

func TestOtoPlayer_ClearThenWriteResumesPlayback(t *testing.T) {
	ctx := &testOtoContext{}
	cache, _ := testOtoContexts(ctx)
	p, err := newOtoPlayer(24000, 1, cache)
	if err != nil {
		t.Fatal(err)
	}
	defer p.Close()
	p.Clear()
	if ctx.players[0].playing {
		t.Fatal("Clear did not pause playback")
	}
	pcm := []byte{1, 2, 3, 4}
	if n, err := p.Write(pcm); n != len(pcm) || err != nil {
		t.Fatalf("Write after Clear = (%d, %v)", n, err)
	}
	if !ctx.players[0].playing || p.Buffered() != len(pcm) {
		t.Fatal("Write after Clear did not resume queued playback")
	}
}
