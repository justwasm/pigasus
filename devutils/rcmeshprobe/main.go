// Command rcmesh-probe probes the agy remote-control mesh surface.
//
// It answers three questions with real calls, using a browser session
// (SAPISIDHASH + Google cookie) captured from antigravity.google.com:
//
//  1. Which instances does this account have, and in what status?
//  2. Does InitiateMeshSession succeed, and for which client/target pairs?
//  3. What is the precondition that gates it?
//
// Evidence this is built on (agy 1.5.19):
//
//	POST https://antigravity.google.com/$rpc/devtools_jetski_boq_api_proto.ApiService/<Method>
//	content-type: application/json+protobuf   (grpc-web JSON)
//
//	InitiateMeshSessionRequest  { target_instance_id(1), client_instance_id(2), web_crypto_pub_key(3) }
//	InitiateMeshSessionResponse { session_id(1), stun_servers(2), turn_servers(3), signaling_timeout_ms(4) }
//	ListInstancesResponse       { instances[], max_connected_instances }
//	InstanceStatus              { UNSPECIFIED=0, CONNECTED=1, DISCONNECTED=2, IDLE=3 }
//
// Credentials come from the environment only; nothing is written to disk.
package main

import (
	"bytes"
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/x509"
	"encoding/json"
	"encoding/pem"
	"flag"
	"fmt"
	"io"
	"net/http"
	"os"
	"strings"
	"time"
)

const (
	apiBase   = "https://antigravity.google.com/$rpc/devtools_jetski_boq_api_proto.ApiService/"
	apiKey    = "AIzaSyCUicsvglkMf8CM2MPlGjopIcIxu3VJEDU"
	callLimit = 25 * time.Second
)

// statusName maps the InstanceStatus enum recovered from the binary.
var statusName = map[int]string{0: "UNSPECIFIED", 1: "CONNECTED", 2: "DISCONNECTED", 3: "IDLE"}

// Instance is one row of ListInstancesResponse, decoded from the grpc-web
// array form: [uuid, [name, version], status, [lastSeenSec, nanos]].
type Instance struct {
	UUID      string
	Name      string
	Version   string
	Status    int
	StatusTxt string
	LastSeen  time.Time
}

// MeshSession is a decoded InitiateMeshSessionResponse.
type MeshSession struct {
	SessionID   string
	STUNServers []string
	ICEServers  []string
	SignalingMS int
}

func main() {
	var (
		list   = flag.Bool("list", false, "list instances")
		matrix = flag.Bool("matrix", false, "try every client/target pair and report the precondition")
		from   = flag.String("from", "", "client_instance_id (default: first CONNECTED/IDLE instance)")
		to     = flag.String("to", "", "target_instance_id")
		dump   = flag.Bool("dump", false, "print raw responses")
		// tokenOnly prints the CLI's own OAuth credential, which is what the
		// signaling endpoints accept (the web session does not: it answers
		// 403 on PollSignalingMessages).
		tokenOnly = flag.Bool("token", false, "print the OAuth access token and exit")
	)
	flag.Parse()

	if *tokenOnly {
		tok, err := oauthToken(context.Background())
		if err != nil {
			fail(err)
		}
		fmt.Print(tok)
		return
	}

	// Everything else needs the browser session: the web host only accepts a
	// SAPISIDHASH, and ListInstances lives there.
	if os.Getenv("AG_COOKIE") == "" || os.Getenv("AG_SAPISIDHASH") == "" {
		fmt.Fprintln(os.Stderr, "rcmesh-probe: AG_COOKIE and AG_SAPISIDHASH must be set")
		os.Exit(2)
	}

	switch {
	case *list:
		insts, max, err := listInstances()
		if err != nil {
			fail(err)
		}
		fmt.Printf("max_connected_instances: %d\n", max)
		fmt.Printf("%-46s %-34s %-18s %-13s %s\n", "UUID", "NAME", "VERSION", "STATUS", "LAST SEEN")
		for _, in := range insts {
			fmt.Printf("%-46s %-34s %-18s %-13s %s\n",
				in.UUID, trunc(in.Name, 34), in.Version, in.StatusTxt, in.LastSeen.Format("2006-01-02 15:04:05"))
		}
	case *matrix:
		runMatrix(*dump)
	default:
		if *from == "" || *to == "" {
			fmt.Fprintln(os.Stderr, "rcmesh-probe: -from and -to are required (or use -list / -matrix)")
			os.Exit(2)
		}
		sess, err := initiateMesh(*from, *to, *dump)
		if err != nil {
			fail(err)
		}
		fmt.Printf("session_id:            %s\n", sess.SessionID)
		fmt.Printf("signaling_timeout_ms:  %d\n", sess.SignalingMS)
		fmt.Printf("stun_servers:          %v\n", sess.STUNServers)
		for _, s := range sess.ICEServers {
			fmt.Printf("ice_server:            %s\n", trunc(s, 160))
		}
	}
}

func fail(err error) {
	fmt.Fprintf(os.Stderr, "rcmesh-probe: %v\n", err)
	os.Exit(1)
}

// listInstances reads the account's instances.
func listInstances() ([]Instance, int, error) {
	raw, err := call("ListInstances", []any{})
	if err != nil {
		return nil, 0, err
	}
	var wire []json.RawMessage
	if err := json.Unmarshal(raw, &wire); err != nil {
		return nil, 0, fmt.Errorf("ListInstances: %w (body %s)", err, trunc(string(raw), 200))
	}
	var out []Instance
	maxConnected := 0
	for _, msg := range wire {
		var rows []json.RawMessage
		if err := json.Unmarshal(msg, &rows); err != nil {
			continue
		}
		// The response is [instances[], maxConnectedInstances].
		for _, row := range rows {
			var one []json.RawMessage
			if err := json.Unmarshal(row, &one); err == nil && len(one) == 4 {
				out = append(out, decodeInstance(one))
				continue
			}
			var n int
			if err := json.Unmarshal(row, &n); err == nil {
				maxConnected = n
			}
		}
	}
	return out, maxConnected, nil
}

// decodeInstance turns [uuid, [name, version], status, [sec, nanos]] into an Instance.
func decodeInstance(f []json.RawMessage) Instance {
	in := Instance{}
	_ = json.Unmarshal(f[0], &in.UUID)
	var meta []string
	if err := json.Unmarshal(f[1], &meta); err == nil && len(meta) == 2 {
		in.Name, in.Version = meta[0], meta[1]
	}
	_ = json.Unmarshal(f[2], &in.Status)
	in.StatusTxt = statusName[in.Status]
	var ts []json.Number
	if err := json.Unmarshal(f[3], &ts); err == nil && len(ts) == 2 {
		if sec, err := ts[0].Int64(); err == nil {
			in.LastSeen = time.Unix(sec, 0).UTC()
		}
	}
	return in
}

// runMatrix tries every ordered client/target pair among the instances and
// prints the outcome, so the precondition can be read off the table.
func runMatrix(dump bool) {
	insts, _, err := listInstances()
	if err != nil {
		fail(err)
	}
	fmt.Printf("instances: %d\n\n", len(insts))
	ok, failCount := 0, 0
	for _, from := range insts {
		for _, to := range insts {
			if from.UUID == to.UUID {
				continue
			}
			_, err := initiateMesh(from.UUID, to.UUID, dump)
			verdict := "OK"
			if err != nil {
				verdict = shortErr(err)
				failCount++
			} else {
				ok++
			}
			fmt.Printf("%-34s (%s, %s) -> %-34s (%s, %s): %s\n",
				trunc(from.Name, 34), from.Version, from.StatusTxt,
				trunc(to.Name, 34), to.Version, to.StatusTxt, verdict)
		}
	}
	fmt.Printf("\nOK=%d  FAIL=%d\n", ok, failCount)
}

// shortErr reduces an RPC error to its status name.
func shortErr(err error) string {
	s := err.Error()
	switch {
	case strings.Contains(s, "Precondition"):
		return "PRECONDITION"
	case strings.Contains(s, "not found"):
		return "NOT_FOUND"
	case strings.Contains(s, "invalid argument"):
		return "INVALID_ARG"
	default:
		return trunc(s, 40)
	}
}

// initiateMesh asks the cloud to open a mesh session between two instances.
func initiateMesh(clientID, targetID string, dump bool) (*MeshSession, error) {
	pub, err := newP256PubKeyPEM()
	if err != nil {
		return nil, err
	}
	// Field order is the proto's: target(1), client(2), pubkey(3).
	raw, err := call("InitiateMeshSession", []any{targetID, clientID, pub})
	if err != nil {
		return nil, err
	}
	if dump {
		fmt.Printf("raw: %s\n", trunc(string(raw), 500))
	}
	var wire []json.RawMessage
	if err := json.Unmarshal(raw, &wire); err != nil {
		return nil, fmt.Errorf("InitiateMeshSession: %w", err)
	}
	sess := &MeshSession{}
	for _, msg := range wire {
		var s string
		if err := json.Unmarshal(msg, &s); err == nil {
			if sess.SessionID == "" && strings.Count(s, "-") >= 4 {
				sess.SessionID = s
				continue
			}
			if n := len(s); n > 0 && s[0] >= '0' && s[0] <= '9' && sess.SignalingMS == 0 {
				fmt.Sscanf(s, "%d", &sess.SignalingMS)
			}
			continue
		}
		var list []string
		if err := json.Unmarshal(msg, &list); err == nil {
			if sess.STUNServers == nil {
				sess.STUNServers = list
			} else {
				sess.ICEServers = list
			}
		}
	}
	return sess, nil
}

// newP256PubKeyPEM mints the SPKI public key the request requires.
//
// The cloud rejects a placeholder: a real P-256 key is mandatory, and the
// session is bound to it (the answer's SDP is authenticated against this
// key's fingerprint).
func newP256PubKeyPEM() (string, error) {
	priv, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		return "", err
	}
	der, err := x509.MarshalPKIXPublicKey(&priv.PublicKey)
	if err != nil {
		return "", err
	}
	return string(pem.EncodeToMemory(&pem.Block{Type: "PUBLIC KEY", Bytes: der})), nil
}

// call posts one grpc-web JSON RPC with the browser session.
func call(method string, body any) ([]byte, error) {
	payload, err := json.Marshal(body)
	if err != nil {
		return nil, err
	}
	req, err := http.NewRequest(http.MethodPost, apiBase+method, bytes.NewReader(payload))
	if err != nil {
		return nil, err
	}
	req.Header.Set("Authorization", os.Getenv("AG_SAPISIDHASH"))
	req.Header.Set("Content-Type", "application/json+protobuf")
	req.Header.Set("Accept", "*/*")
	req.Header.Set("Origin", "https://antigravity.google.com")
	req.Header.Set("Referer", "https://antigravity.google.com/")
	req.Header.Set("X-Goog-Api-Key", apiKey)
	req.Header.Set("X-Goog-Authuser", "0")
	req.Header.Set("X-User-Agent", "grpc-web-javascript/0.1")
	req.Header.Set("User-Agent", "Mozilla/5.0 (Macintosh; Intel Mac OS X 10_15_7) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/158.0.0.0 Safari/537.36")
	// The captured value is a whole Cookie header (semicolon-separated), so it is
	// set verbatim rather than parsed into one cookie.
	req.Header.Set("Cookie", os.Getenv("AG_COOKIE"))

	client := &http.Client{Timeout: callLimit}
	resp, err := client.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	raw, err := io.ReadAll(io.LimitReader(resp.Body, 4<<20))
	if err != nil {
		return nil, err
	}
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("%s: HTTP %d: %s", method, resp.StatusCode, trunc(string(raw), 200))
	}
	return raw, nil
}

func trunc(s string, n int) string {
	if len(s) <= n {
		return s
	}
	return s[:n] + "…"
}
