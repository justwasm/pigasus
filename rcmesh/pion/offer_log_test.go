//go:build !js && !wasip1 && !wasm

package rcmeshpion_test

// offer_log_test.go — the client half must be able to say what it is doing.
//
// Before this, entering the handshake was silent from the client's side:
// `meshdial -debug` printed discovery, the session mint and the release, and
// nothing at all for the 20-25 s the handshake actually takes. That is exactly
// the stretch where the three failure modes look identical from outside —
// "the answer never arrived", "ICE never connected", "the P-256 challenge
// failed" — so a broken mesh had no diagnosable intermediate state.
//
// The fix has two halves and either one alone leaves the gap open:
//
//	1. OfferPeer must route its events through PeerConfig.Logf.
//	2. meshdial must actually supply one when it builds the peer.
//
// (1) is asserted here with a real in-process pair: a genuine offer, a genuine
// answer, and the assertion that the client emitted ICE and peer-state lines.
// (2) is a one-line property of meshdial and is pinned by its own source; a
// test that reached into it would need a cloud session, so it is recorded in
// docs/guide/remote-control.md instead.

import (
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/x509"
	"encoding/pem"
	"net/http"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/justwasm/pigasus/rcmesh"
	mesh "github.com/justwasm/pigasus/rcmesh/pion"
)

// logRecorder collects the offerer's lines. PeerConfig.Logf may be called from
// the Pion goroutines, so the slice needs a lock.
type logRecorder struct {
	mu    sync.Mutex
	lines []string
}

func (r *logRecorder) logf(format string, args ...any) {
	r.mu.Lock()
	defer r.mu.Unlock()
	// Only the format string matters for the prefix checks below; formatting
	// the args would need a writer and buys nothing here.
	r.lines = append(r.lines, format)
}

func (r *logRecorder) has(prefix string) bool {
	r.mu.Lock()
	defer r.mu.Unlock()
	for _, l := range r.lines {
		if strings.HasPrefix(l, prefix) {
			return true
		}
	}
	return false
}

func (r *logRecorder) snapshot() []string {
	r.mu.Lock()
	defer r.mu.Unlock()
	return append([]string(nil), r.lines...)
}

// TestOfferPeerLogsItsHandshake pins that the client half emits its own state.
//
// It drives NewOffer against NewAnswer with a real SDP exchange — the same
// shape dial.go uses — and then waits for the ICE callbacks. AuthorizedKeys is
// left empty on purpose: the handshake will refuse at the challenge step, and
// that is fine, because the ICE and peer-state transitions fire before it. The
// point is that they fire at all.
func TestOfferPeerLogsItsHandshake(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 40*time.Second)
	defer cancel()

	priv, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatalf("generate key: %v", err)
	}
	der, err := x509.MarshalPKIXPublicKey(&priv.PublicKey)
	if err != nil {
		t.Fatalf("marshal key: %v", err)
	}
	pemKey := string(pem.EncodeToMemory(&pem.Block{Type: "PUBLIC KEY", Bytes: der}))

	rec := &logRecorder{}
	offer, err := mesh.NewOffer(ctx, rcmesh.PeerConfig{
		IdentityKey:   priv,
		Logf:          rec.logf,
		GatherTimeout: 10 * time.Second,
	})
	if err != nil {
		t.Fatalf("NewOffer: %v", err)
	}
	defer offer.Close()

	// The answerer is built the way the host builds it.
	answer, err := mesh.NewAnswer(ctx, offer.OfferSDP(), rcmesh.PeerConfig{
		AuthorizedKeys: []string{pemKey},
		Handler:        http.NotFoundHandler(),
		AuthTimeout:    10 * time.Second,
		GatherTimeout:  10 * time.Second,
	})
	if err != nil {
		t.Fatalf("NewAnswer: %v", err)
	}
	defer answer.Close()

	if err := offer.SetAnswer(answer.AnswerSDP()); err != nil {
		// SetAnswer can refuse without the peer's authorized keys; the ICE and
		// peer-state lines are emitted regardless, which is this test's point.
		t.Logf("SetAnswer: %v (tolerated: the log assertions are what matter)", err)
	}

	// State callbacks are asynchronous; poll rather than sleeping a fixed time.
	deadline := time.Now().Add(15 * time.Second)
	for time.Now().Before(deadline) {
		if rec.has("mesh: ICE connection") || rec.has("mesh: peer state") {
			return
		}
		time.Sleep(25 * time.Millisecond)
	}
	t.Fatalf("the client half emitted no ICE or peer-state line; got %v", rec.snapshot())
}

// TestOfferPeerLogfIsOptional pins that a nil Logf is a normal, silent case:
// the library must not panic when a caller does not want logging. That is the
// default for every non-debug caller.
func TestOfferPeerLogfIsOptional(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()

	offer, err := mesh.NewOffer(ctx, rcmesh.PeerConfig{GatherTimeout: 10 * time.Second})
	if err != nil {
		t.Fatalf("NewOffer with a nil Logf: %v", err)
	}
	// Closing exercises the state callbacks with Logf still nil.
	if err := offer.Close(); err != nil {
		t.Errorf("Close: %v", err)
	}
}
