// Package meshdial turns "a host instance id" into an authenticated mesh
// session in one call.
//
// Every caller of the mesh client needs the same four steps, and getting any of
// them wrong produces an error that says nothing useful:
//
//  1. ListInstances — find the target, and find a DISCONNECTED instance to act
//     as this client. The cloud refuses a CONNECTED one as the client half.
//  2. InitiateMeshSession on the *tunnel* host with the CLI's OAuth token.
//  3. rcmesh.Dial — offer, answer, ICE, channel-bound P-256 authentication.
//  4. Release the cloud slot on failure and on close. The cloud grants one mesh
//     session per target, and a session that is minted but never negotiated
//     holds it, so the next dial answers "Precondition check failed" with no
//     hint as to why.
//
// The two hosts matter and are not interchangeable:
//
//	antigravity.google.com/$rpc/...ApiService/ListInstances   grpc-web array body
//	jetski-webchannel.googleapis.com/v1internal:...           protojson object body
//
// Both accept the CLI's OAuth bearer token. The host's own mesh manager polls
// the tunnel host, so a session minted on the web host is invisible to it —
// measured: sixteen sessions minted there, one offer stored, zero answers.
package meshdial

import (
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/x509"
	"encoding/json"
	"encoding/pem"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"
	"time"

	"github.com/justwasm/pigasus/endpoints"
	"github.com/justwasm/pigasus/internal/features/auth"
	"github.com/justwasm/pigasus/rcmesh"
	_ "github.com/justwasm/pigasus/rcmesh/pion"
)

// defaultWebBase hosts ListInstances and the revoke that frees a slot.
const defaultWebBase = "https://antigravity.google.com/$rpc/devtools_jetski_boq_api_proto.ApiService/"

// webBase and tokenSource are variables so a test can point them at a local
// server and a fixed credential. Production never reassigns them.
var (
	webBase     = defaultWebBase
	tokenSource = loadToken
)

// Instance status values, from InstanceStatus in api.proto.
const (
	StatusUnspecified  = 0
	StatusConnected    = 1
	StatusDisconnected = 2
	StatusIdle         = 3
)

// StatusName renders an InstanceStatus for operator output. The spelling comes
// from the enum in api.proto, so a listing reads the same way the cloud JSON
// does rather than inventing new words for the same states.
func StatusName(status int) string {
	switch status {
	case StatusConnected:
		return "CONNECTED"
	case StatusDisconnected:
		return "DISCONNECTED"
	case StatusIdle:
		return "IDLE"
	default:
		return "UNSPECIFIED"
	}
}

// Instance is one row of ListInstancesResponse.
type Instance struct {
	ID      string
	Name    string
	Version string
	Status  int
}

// Config is everything a dial needs.
type Config struct {
	// Target is the instance to drive. Empty picks the first CONNECTED one.
	Target string
	// Client is this process's instance id. Empty picks the first DISCONNECTED
	// one, because the cloud refuses a CONNECTED instance as the client half.
	Client string
	// Identity signs the host's challenge. Empty generates a fresh P-256 key,
	// which is correct for a one-shot client: the public half is what
	// InitiateMeshSession binds the session to.
	Identity *ecdsa.PrivateKey
	// Timeout bounds the whole handshake. Zero means 90s — the cloud's own
	// signalingTimeoutMs (15s) is too short for a TURN-relayed path, measured.
	Timeout time.Duration
	// Logf, when set, receives one line per step. Nil discards everything.
	Logf func(format string, args ...any)
}

// Session is an authenticated mesh session plus the instance ids that produced
// it. Close releases the cloud slot, so a caller that abandons a session does
// not block every later dial.
type Session struct {
	rcmesh.OfferSession
	// ClientID is the instance that minted the session. A caller that pushes
	// frames must use this id in the envelope's instanceUuid.
	ClientID string
	// TargetID is the host being driven.
	TargetID string
}

// Dial resolves the instances, mints a session, authenticates, and returns it.
func Dial(ctx context.Context, cfg Config) (*Session, error) {
	logf := cfg.Logf
	if logf == nil {
		logf = func(string, ...any) {}
	}
	timeout := cfg.Timeout
	if timeout <= 0 {
		timeout = 90 * time.Second
	}
	key := cfg.Identity
	if key == nil {
		generated, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
		if err != nil {
			return nil, err
		}
		key = generated
	}

	instances, err := ListInstances(ctx)
	if err != nil {
		return nil, fmt.Errorf("meshdial: list instances: %w", err)
	}
	target := cfg.Target
	if target == "" {
		for _, in := range instances {
			if in.Status == StatusConnected {
				target = in.ID
				logf("meshdial: target %s (%s) [CONNECTED]", in.Name, in.Version)
				break
			}
		}
	} else if targetID, err := ResolveInstance(instances, target); err == nil {
		// The caller may name the host instead of pasting its id. Resolve it
		// HERE, because the client pick below compares against instance ids: a
		// name that never becomes an id made `in.ID != target` always true, so
		// the target could be chosen as its own client and the call answered
		// 404 — measured.
		target = targetID
	}
	if target == "" {
		return nil, errors.New("meshdial: no CONNECTED instance to drive")
	}
	client := cfg.Client
	if client == "" {
		// Any instance on the account can be the client half; its InstanceStatus
		// is not a gate, and must not be treated as one.
		//
		// 【一手】 2026-11-30: a DISCONNECTED instance answered
		// initiateMeshSession 200 while a CONNECTED instance on the same
		// target answered 400 — the refusal is per (client, target) pair,
		// not per instance state. And InstanceStatus itself is only the
		// cloud's read of the tunnel's liveness, which lags and flaps: a
		// second daemon on the same instance id churns the tunnel session,
		// and the row then sits at DISCONNECTED (status 2) for minutes
		// while that same instance is perfectly dialable — measured, the
		// row read DISCONNECTED and the very next connect answered "4".
		//
		// So the order below is only a preference. A CONNECTED pigasus
		// instance first (its daemon certainly runs mesh signaling), then
		// any CONNECTED instance, then anything that is not the target.
		pick := func(pred func(Instance) bool) string {
			for _, in := range instances {
				if in.ID != target && pred(in) {
					return in.ID
				}
			}
			return ""
		}
		client = pick(func(in Instance) bool {
			return in.Status == StatusConnected && strings.HasPrefix(in.Name, "pigasus")
		})
		if client == "" {
			client = pick(func(in Instance) bool { return in.Status == StatusConnected })
		}
		if client == "" {
			client = pick(func(Instance) bool { return true })
		}
		if client != "" {
			logf("meshdial: client %s", client)
		}
	}
	if client == "" {
		return nil, errors.New("meshdial: no other instance to act as the client; pass Config.Client")
	}

	signaler := tunnelSignaler{token: tokenSource}
	opener := func(ctx context.Context, targetID, pubKeyPEM string) (rcmesh.MeshSession, error) {
		sess, err := mint(ctx, targetID, client, pubKeyPEM, logf)
		if err == nil {
			return sess, nil
		}
		if !isPrecondition(err) {
			return sess, err
		}
		// The pair is still reserved by a session whose owner never released
		// it. The common cause is an owner that died without closing: the
		// release runs from Session.Close, and a process killed by a signal
		// never gets there. Measured: a TUI whose pty harness SIGKILLed it
		// left the (client, target) pair in place, and every later dial
		// answered FAILED_PRECONDITION until the pair was revoked by hand.
		//
		// Revoking and retrying once turns that from "restart the host or run
		// the probe's clear script" into something a user never sees. One
		// retry, not a loop: a second refusal is not a stale pair and must
		// reach the caller.
		logf("meshdial: precondition refused for %s→%s; revoking the stale pair and retrying", client, target)
		if rerr := Revoke(ctx, target, client); rerr != nil {
			logf("meshdial: revoke failed: %v", rerr)
		}
		return mint(ctx, targetID, client, pubKeyPEM, logf)
	}
	dialCfg := rcmesh.DialConfig{
		ClientInstanceID: client,
		TargetInstanceID: target,
		Opener:           opener,
		Signaler:         signaler,
		// PeerConfig.Logf is what makes the ICE/auth phase visible. It was left
		// unset, so `-debug` printed discovery, the mint and the release, and
		// then nothing at all for the 20-25 s the handshake actually takes —
		// the one stretch where a failure is hardest to diagnose (ICE never
		// connecting vs. the answer never arriving vs. the P-256 challenge
		// failing all looked identical from the outside).
		Peer: rcmesh.PeerConfig{IdentityKey: key, Logf: logf},
		Release: func(ctx context.Context, sessionID string) error {
			logf("meshdial: releasing session %s", sessionID)
			return Revoke(ctx, target, client)
		},
	}
	session, err := rcmesh.Dial(ctx, dialCfg)
	if err != nil {
		return nil, err
	}
	return &Session{OfferSession: session, ClientID: client, TargetID: target}, nil
}

// ResolveInstance turns what a user typed into an instance id.
//
// An exact id wins, then an exact name, then a unique name prefix. An ambiguous
// match is an error listing the candidates: driving the wrong machine is not a
// mistake to make silently. `remote-control list` prints both columns, so a name
// has to work — nobody pastes a UUID twice.
func ResolveInstance(instances []Instance, want string) (string, error) {
	want = strings.TrimSpace(want)
	if want == "" {
		return "", errors.New("meshdial: empty instance")
	}
	for _, in := range instances {
		if in.ID == want {
			return in.ID, nil
		}
	}
	var byName, byPrefix []Instance
	for _, in := range instances {
		switch {
		case in.Name == want:
			byName = append(byName, in)
		case strings.HasPrefix(in.Name, want):
			byPrefix = append(byPrefix, in)
		}
	}
	pick := func(list []Instance) (string, error) {
		if len(list) == 1 {
			return list[0].ID, nil
		}
		names := make([]string, 0, len(list))
		for _, in := range list {
			names = append(names, in.Name+" ("+in.ID+")")
		}
		return "", fmt.Errorf("%q matches %d instances: %s", want, len(list), strings.Join(names, ", "))
	}
	if len(byName) > 0 {
		return pick(byName)
	}
	if len(byPrefix) > 0 {
		return pick(byPrefix)
	}
	return "", fmt.Errorf("no instance named %q; run `remote-control list` to see them", want)
}

// ListInstances reads the account's instances from the web host.
func ListInstances(ctx context.Context) ([]Instance, error) {
	raw, err := callWeb(ctx, "ListInstances", []any{})
	if err != nil {
		return nil, err
	}
	var wire []json.RawMessage
	if err := json.Unmarshal(raw, &wire); err != nil {
		return nil, err
	}
	var out []Instance
	for _, msg := range wire {
		var rows []json.RawMessage
		if json.Unmarshal(msg, &rows) != nil {
			continue
		}
		for _, row := range rows {
			var one []json.RawMessage
			if json.Unmarshal(row, &one) != nil || len(one) != 4 {
				continue
			}
			in := Instance{}
			_ = json.Unmarshal(one[0], &in.ID)
			var meta []string
			if json.Unmarshal(one[1], &meta) == nil && len(meta) == 2 {
				in.Name, in.Version = meta[0], meta[1]
			}
			_ = json.Unmarshal(one[2], &in.Status)
			out = append(out, in)
		}
	}
	return out, nil
}

// Revoke frees the (client, target) pair so the target's mesh slot is usable
// again. Scope 1 is SCOPE_THIS_INSTANCE.
func Revoke(ctx context.Context, target, client string) error {
	_, err := callWeb(ctx, "RevokeAuthorizedDevice", []any{target, client, 1, "meshdial release"})
	return err
}

// isPrecondition reports whether err is the cloud refusing a session because
// the (client, target) pair is already reserved.
//
// The cloud words it as HTTP 400 FAILED_PRECONDITION "Precondition check
// failed." and names nothing else, so the check has to be on both spellings:
// the JSON status and the human message.
func isPrecondition(err error) bool {
	if err == nil {
		return false
	}
	msg := err.Error()
	return strings.Contains(msg, "Precondition check failed") ||
		strings.Contains(msg, "FAILED_PRECONDITION")
}

// mint calls InitiateMeshSession on the tunnel host.
func mint(ctx context.Context, target, client, pubKeyPEM string, logf func(string, ...any)) (rcmesh.MeshSession, error) {
	raw, err := call(ctx, "initiateMeshSession", map[string]any{
		"targetInstanceId": target,
		"clientInstanceId": client,
		"webCryptoPubKey":  pubKeyPEM,
	})
	if err != nil {
		return rcmesh.MeshSession{}, err
	}
	sess, err := decodeMeshSession(raw)
	if err != nil {
		return rcmesh.MeshSession{}, err
	}
	sess.ClientID = client
	logf("meshdial: session %s", sess.SessionID)
	return sess, nil
}

// decodeMeshSession reads the tunnel host's protojson answer.
//
// signalingTimeoutMs is an int64, and protojson renders int64 as a *string*
// ("15000"), so decoding it into an int fails and silently rejects the whole
// response. json.Number accepts both spellings.
func decodeMeshSession(raw []byte) (rcmesh.MeshSession, error) {
	var obj struct {
		SessionID   string      `json:"sessionId"`
		STUNServers []string    `json:"stunServers"`
		TurnServers []string    `json:"turnServers"`
		SignalingMS json.Number `json:"signalingTimeoutMs"`
	}
	if err := json.Unmarshal(raw, &obj); err != nil || obj.SessionID == "" {
		return rcmesh.MeshSession{}, fmt.Errorf("meshdial: unreadable mesh session: %s", truncate(string(raw), 200))
	}
	sess := rcmesh.MeshSession{SessionID: obj.SessionID, SignalingTimeout: 90 * time.Second}
	for _, u := range obj.STUNServers {
		sess.ICEServers = append(sess.ICEServers, rcmesh.ICEServer{URLs: []string{u}})
	}
	for _, r := range obj.TurnServers {
		var ice struct {
			URLs     []string `json:"urls"`
			Username string   `json:"username"`
			Cred     string   `json:"credential"`
		}
		if json.Unmarshal([]byte(r), &ice) != nil {
			continue
		}
		sess.ICEServers = append(sess.ICEServers, rcmesh.ICEServer{URLs: ice.URLs, Username: ice.Username, Credential: ice.Cred})
	}
	// The cloud's own window (15s) bounds signaling, not ICE. A TURN-relayed
	// path routinely needs longer, so it is a floor rather than a value.
	if ms, err := obj.SignalingMS.Int64(); err == nil && time.Duration(ms)*time.Millisecond > sess.SignalingTimeout {
		sess.SignalingTimeout = time.Duration(ms) * time.Millisecond
	}
	return sess, nil
}

// tunnelSignaler speaks signaling where the host's manager polls.
//
// Bodies are protojson objects here; the web host takes grpc-web arrays for the
// same messages. Polls are bounded because the cloud long-polls: an unbounded
// poll spends the whole signaling budget inside one call.
type tunnelSignaler struct {
	token func(context.Context) (string, error)
}

func (s tunnelSignaler) Poll(ctx context.Context, req rcmesh.PollRequest) (rcmesh.PollResponse, error) {
	pollCtx, cancel := context.WithTimeout(ctx, 2*time.Second)
	defer cancel()
	body := map[string]any{"includeAuthorizedKeys": req.IncludeAuthorizedKeys}
	if req.SessionID != "" {
		body["sessionId"] = req.SessionID
	}
	if req.InstanceID != "" {
		body["instanceId"] = req.InstanceID
	}
	if req.AfterTimestamp != "" {
		body["afterTimestamp"] = req.AfterTimestamp
	}
	raw, err := call(pollCtx, "pollSignalingMessages", body)
	if err != nil {
		if pollCtx.Err() != nil && ctx.Err() == nil {
			return rcmesh.PollResponse{}, nil // long-poll expired, nothing new
		}
		return rcmesh.PollResponse{}, err
	}
	var wire struct {
		Messages []struct {
			SessionID string `json:"sessionId"`
			Payload   string `json:"payload"`
			CreatedAt string `json:"createdAt"`
		} `json:"messages"`
		AuthorizedKeyBundle *struct {
			WebCryptoPubKeys []string `json:"webCryptoPubKeys"`
			Delivered        bool     `json:"delivered"`
		} `json:"authorizedKeyBundle"`
	}
	if err := json.Unmarshal(raw, &wire); err != nil {
		return rcmesh.PollResponse{}, err
	}
	out := rcmesh.PollResponse{}
	for _, m := range wire.Messages {
		out.Messages = append(out.Messages, rcmesh.SignalingMessageDetails{
			SessionID: m.SessionID, Payload: m.Payload, CreatedAt: m.CreatedAt,
		})
	}
	if b := wire.AuthorizedKeyBundle; b != nil {
		out.AuthorizedKeyBundle = &rcmesh.AuthorizedKeyBundle{WebCryptoPubKeys: b.WebCryptoPubKeys, Delivered: b.Delivered}
	}
	return out, nil
}

func (s tunnelSignaler) Send(ctx context.Context, req rcmesh.SendRequest) error {
	_, err := call(ctx, "sendSignalingMessage", map[string]any{
		"sessionId":   req.SessionID,
		"payload":     req.Payload,
		"messageId":   req.MessageID,
		"senderId":    req.SenderID,
		"recipientId": req.RecipientID,
		"payloadType": req.PayloadType,
	})
	return err
}

// call posts one protojson RPC to the tunnel host with the CLI's OAuth token.
func call(ctx context.Context, method string, body any) ([]byte, error) {
	token, err := tokenSource(ctx)
	if err != nil {
		return nil, err
	}
	payload, err := json.Marshal(body)
	if err != nil {
		return nil, err
	}
	url := strings.TrimSuffix(endpoints.DefaultSendSignaling, "sendSignalingMessage") + method
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, url, strings.NewReader(string(payload)))
	if err != nil {
		return nil, err
	}
	req.Header.Set("Authorization", "Bearer "+token)
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Accept", "application/json")
	return do(req, method)
}

// callWeb posts one grpc-web RPC to the web host.
//
// No API key: the key belongs to a different Cloud project than the OAuth
// client, and the server rejects the pair with CONSUMER_INVALID.
func callWeb(ctx context.Context, method string, body any) ([]byte, error) {
	token, err := tokenSource(ctx)
	if err != nil {
		return nil, err
	}
	payload, err := json.Marshal(body)
	if err != nil {
		return nil, err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, webBase+method, strings.NewReader(string(payload)))
	if err != nil {
		return nil, err
	}
	req.Header.Set("Authorization", "Bearer "+token)
	req.Header.Set("Content-Type", "application/json+protobuf")
	req.Header.Set("Accept", "*/*")
	req.Header.Set("X-Goog-Authuser", "0")
	return do(req, method)
}

func do(req *http.Request, method string) ([]byte, error) {
	resp, err := (&http.Client{Timeout: 25 * time.Second}).Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	raw, err := io.ReadAll(io.LimitReader(resp.Body, 4<<20))
	if err != nil {
		return nil, err
	}
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("%s: HTTP %d: %s", method, resp.StatusCode, truncate(string(raw), 200))
	}
	return raw, nil
}

// loadToken reads the CLI's own OAuth credential — the one the host's tunnel
// presents, so both halves of the conversation share one identity.
func loadToken(ctx context.Context) (string, error) {
	tok, err := auth.LoadTokenUnified()
	if err != nil {
		return "", err
	}
	if fresh, _, err := tok.RefreshIfNeeded(ctx); err == nil && fresh != nil && fresh.Token.AccessToken != "" {
		return fresh.Token.AccessToken, nil
	}
	if tok.Token.AccessToken != "" {
		return tok.Token.AccessToken, nil
	}
	return "", errors.New("meshdial: no access token")
}

// PublicKeyPEM renders the identity key's public half, which is what
// InitiateMeshSession binds the session to.
func PublicKeyPEM(key *ecdsa.PrivateKey) (string, error) {
	if key == nil {
		return "", errors.New("meshdial: nil identity key")
	}
	der, err := x509.MarshalPKIXPublicKey(&key.PublicKey)
	if err != nil {
		return "", err
	}
	return string(pem.EncodeToMemory(&pem.Block{Type: "PUBLIC KEY", Bytes: der})), nil
}

func truncate(s string, n int) string {
	if len(s) <= n {
		return s
	}
	return s[:n] + "…"
}
