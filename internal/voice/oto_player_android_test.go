//go:build android && !cgo

package voice

import (
	"errors"
	"testing"
)

func TestOtoPlayer_AndroidWithoutCGORejectsPlayback(t *testing.T) {
	p, err := NewOtoPlayer(24000, 1)
	if p != nil || !errors.Is(err, errAndroidSpeakerUnavailable) {
		t.Fatalf("constructor = (%v, %v), want unsupported speaker error", p, err)
	}
	if n, err := (&OtoPlayer{}).Write([]byte{1, 2}); n != 0 || !errors.Is(err, errAndroidSpeakerUnavailable) {
		t.Fatalf("Write = (%d, %v), want unsupported speaker error", n, err)
	}
}
