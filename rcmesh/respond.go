package rcmesh

// respond.go — the responder half of the channel-bound handshake.
//
// `Authenticator` verifies a challenge-response: it mints the nonce, accepts
// one `response`, and checks the signature against the keys the signaling
// service vouched for. The other side of that exchange — signing a challenge
// with the local identity key — had no home here, because the host (which
// answers) was the only side the clone implemented.
//
// A client that drives a remote host is the *responder*: the host sends the
// challenge, the client signs it. This file is that half.
//
// # Evidence
//
// 【一手】 agy 1.5.19: the handshake is symmetric and the offerer responds.
// The signature covers SHA-256 over
//
//	LP(nonce) || LP(LP(min(localFP, remoteFP)) || LP(max(localFP, remoteFP)))
//
// with `LP(x) = BE32(len(x)) || x`, and the signature is raw P-256 r[32]||s[32]
// — the same shape `VerifySignature` checks and `Authenticator.Accept` requires
// (`response.Type == "response"`, `response.PubKey` = the signer's SPKI PEM).

import (
	"crypto/ecdsa"
	"crypto/rand"
	"crypto/sha256"
	"crypto/x509"
	"encoding/pem"
	"errors"
	"fmt"
)

// Responder signs the peer's challenge with a local P-256 identity key.
//
// The fingerprints are the same pair the verifier used, in either order:
// ChannelBindingPayload sorts them, so both sides derive one payload.
type Responder struct {
	key      *ecdsa.PrivateKey
	localFP  string
	remoteFP string
	consumed bool
}

// NewResponder builds the client half of the handshake.
//
// localFingerprint is this peer's own DTLS fingerprint (from its SDP) and
// remoteFingerprint is the host's (from the answer). Both are required: the
// binding is over the pair, so a responder that guessed either one would
// produce a signature the host rejects.
func NewResponder(key *ecdsa.PrivateKey, localFingerprint, remoteFingerprint string) (*Responder, error) {
	if key == nil || key.Curve == nil {
		return nil, errors.New("rcmesh: responder needs a P-256 private key")
	}
	if key.Curve.Params().Name != "P-256" {
		return nil, fmt.Errorf("%w: expected P-256", ErrAuthentication)
	}
	if localFingerprint == "" || remoteFingerprint == "" {
		return nil, fmt.Errorf("%w: missing channel binding", ErrAuthentication)
	}
	return &Responder{key: key, localFP: localFingerprint, remoteFP: remoteFingerprint}, nil
}

// Respond signs one challenge and returns the message to send back.
//
// It refuses a second call: the reference consumes exactly one response per
// session (`Authenticator.Accept` sets `consumed` for the same reason).
func (r *Responder) Respond(challenge AuthMessage) (AuthMessage, error) {
	if challenge.Type != "challenge" {
		return AuthMessage{}, fmt.Errorf("%w: expected challenge", ErrAuthentication)
	}
	if len(challenge.Challenge) == 0 {
		return AuthMessage{}, fmt.Errorf("%w: empty challenge", ErrAuthentication)
	}
	if r.consumed {
		return AuthMessage{}, fmt.Errorf("%w: challenge already answered", ErrAuthentication)
	}
	payload := ChannelBindingPayload(challenge.Challenge, r.localFP, r.remoteFP)
	sig, err := signP256(r.key, payload)
	if err != nil {
		return AuthMessage{}, err
	}
	r.consumed = true
	return AuthMessage{
		Type:      "response",
		Signature: sig,
		PubKey:    responderPublicPEM(r.key),
	}, nil
}

// signP256 produces the reference's raw r[32]||s[32] signature over SHA-256.
func signP256(key *ecdsa.PrivateKey, payload []byte) ([]byte, error) {
	digest := sha256.Sum256(payload)
	r, s, err := ecdsa.Sign(rand.Reader, key, digest[:])
	if err != nil {
		return nil, err
	}
	out := make([]byte, 64)
	r.FillBytes(out[:32])
	s.FillBytes(out[32:])
	return out, nil
}

// responderPublicPEM encodes the signer's public key the way the verifier
// parses it: a PKIX "PUBLIC KEY" PEM block.
func responderPublicPEM(key *ecdsa.PrivateKey) string {
	der, err := x509.MarshalPKIXPublicKey(&key.PublicKey)
	if err != nil {
		return ""
	}
	return string(pem.EncodeToMemory(&pem.Block{Type: "PUBLIC KEY", Bytes: der}))
}
