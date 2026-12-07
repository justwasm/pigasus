// Package wirehistory retains conversation-scoped model requests and compares
// their host-observed system, tool and message fields. It does not capture the
// final HTTP envelope or prove provider cache reuse. Digests cover complete
// fields before retention limits are applied; retained text is bounded.
//
// The package sits in the core tier so Web, TUI and their inspectors can share
// one implementation without upward dependencies.
package wirehistory

import (
	"crypto/sha256"
	"encoding/hex"
	"strconv"
	"strings"
	"sync"
	"time"
	"unicode/utf8"
)

const (
	// DefaultMaxCalls bounds the retained calls per conversation. A long turn
	// makes several calls (one per tool round); 64 covers a dozen turns of tool
	// use, which is more than the reader scrolls.
	DefaultMaxCalls = 64
	// DefaultMaxConversations bounds how many conversations keep history at
	// once.
	DefaultMaxConversations = 16
	// DefaultMaxText bounds one retained field.
	DefaultMaxText = 16 << 10
	// DefaultMaxMessages bounds the message list retained per call.
	DefaultMaxMessages = 256
)

// KindConversation marks a tool-enabled model call, not a user-turn count.
const KindConversation = "conversation"

// KindNoTools marks a model call without tool declarations; it does not imply compaction.
const KindNoTools = "no-tools"

// KindCheckpoint marks an explicitly identified compaction or summarization call.
const KindCheckpoint = "checkpoint"

// Message is one message of a call, with the digest used for comparison.
type Message struct {
	Role   string
	Digest string
	Bytes  int
	// Text is the rendered message, bounded. The digest is computed over the
	// whole message before truncation, so a truncated tail cannot look equal to
	// a different message that shares its head.
	Text      string
	Truncated bool
}

// Call is one retained model call.
type Call struct {
	Index     int
	At        time.Time
	Model     string
	Kind      string
	System    Message
	Tools     Message
	Messages  []Message
	Truncated bool
}

// Input is one call as the host observed it, before retention limits apply.
type Input struct {
	RequestType string
	Model       string
	System      string
	Tools       []string
	Messages    [][2]string
}

// Store retains a bounded sequence of model calls per conversation.
//
// A host that owns one conversation per dispatcher holds its own Store; a host
// with a single process-wide session uses Shared.
type Store struct {
	maxCalls         int
	maxConversations int
	maxText          int
	maxMessages      int

	mu     sync.RWMutex
	values map[string]*history
	order  []string
}

type history struct {
	calls []Call
	// turns counts tool-enabled conversation calls, not user turns.
	turns int
}

// New returns a store with the default bounds.
func New() *Store {
	return &Store{
		maxCalls:         DefaultMaxCalls,
		maxConversations: DefaultMaxConversations,
		maxText:          DefaultMaxText,
		maxMessages:      DefaultMaxMessages,
		values:           make(map[string]*history),
	}
}

var shared = New()

// Shared is the process-wide store. Hosts that run one session in the process
// (the TUI) record and read through it; hosts that own a dispatcher keep their
// own store so two servers in one test do not share a key space.
func Shared() *Store { return shared }

// Record retains one model call for the conversation.
//
// It runs on the turn path, so it holds no execution lock and keeps only
// bounded, owned copies.
func (s *Store) Record(conversationID string, in Input) {
	if s == nil || conversationID == "" || len(conversationID) > 256 {
		return
	}
	call := Call{
		At:     time.Now().UTC(),
		Model:  bounded(in.Model, 256, s.maxText),
		System: field(in.System, s.maxText),
		// Tool declarations are order sensitive on the wire, so the digest
		// covers them in the order they were sent.
		Tools: field(strings.Join(in.Tools, "\x00"), s.maxText),
	}
	switch {
	case in.RequestType == "checkpoint":
		call.Kind = KindCheckpoint
	case len(in.Tools) == 0:
		call.Kind = KindNoTools
	default:
		call.Kind = KindConversation
	}
	for i, m := range in.Messages {
		if i >= s.maxMessages {
			call.Truncated = true
			break
		}
		msg := field(m[1], s.maxText)
		msg.Role = bounded(m[0], 64, s.maxText)
		msg.Digest = digestOf(m[0], m[1])
		call.Messages = append(call.Messages, msg)
	}

	s.mu.Lock()
	defer s.mu.Unlock()
	h := s.values[conversationID]
	if h == nil {
		s.storeLocked(conversationID, &history{})
		h = s.values[conversationID]
	}
	if len(h.calls) < s.maxCalls {
		call.Index = len(h.calls)
		h.calls = append(h.calls, call)
	} else {
		// Ring: the retained window stays the most recent calls.
		call.Index = h.calls[0].Index + len(h.calls)
		copy(h.calls, h.calls[1:])
		h.calls[len(h.calls)-1] = call
	}
	if call.Kind == KindConversation {
		h.turns++
	}
}

// Calls returns owned copies and the cumulative tool-enabled call count.
func (s *Store) Calls(conversationID string) ([]Call, int, bool) {
	if s == nil {
		return nil, 0, false
	}
	s.mu.RLock()
	defer s.mu.RUnlock()
	h := s.values[conversationID]
	if h == nil {
		return nil, 0, false
	}
	out := make([]Call, len(h.calls))
	copy(out, h.calls)
	for i := range out {
		out[i].Messages = append([]Message(nil), out[i].Messages...)
	}
	return out, h.turns, true
}

// Body resolves a retained message or prologue by its ID.
//
// The call list carries digests, not text: a conversation's history is far
// larger than one page, and the reader fetches only what it opens. IDs are
// w-<callIndex>-<part>, where part is "sys", "tools", or a message index.
func (s *Store) Body(conversationID, id string) (text string, truncated bool, ok bool) {
	parts := strings.Split(id, "-")
	if len(parts) != 3 || parts[0] != "w" {
		return "", false, false
	}
	callIndex, err := strconv.Atoi(parts[1])
	if err != nil || callIndex < 0 {
		return "", false, false
	}
	calls, _, found := s.Calls(conversationID)
	if !found {
		return "", false, false
	}
	for i := range calls {
		if calls[i].Index != callIndex {
			continue
		}
		switch parts[2] {
		case "sys":
			return calls[i].System.Text, calls[i].System.Truncated, true
		case "tools":
			return calls[i].Tools.Text, calls[i].Tools.Truncated, true
		}
		messageIndex, msgErr := strconv.Atoi(parts[2])
		if msgErr != nil || messageIndex < 0 || messageIndex >= len(calls[i].Messages) {
			return "", false, false
		}
		m := calls[i].Messages[messageIndex]
		return m.Text, m.Truncated, true
	}
	return "", false, false
}

// storeLocked records value under key, evicting the oldest conversations beyond
// the bound. Callers hold s.mu.
func (s *Store) storeLocked(key string, value *history) {
	s.order = append(s.order, key)
	s.values[key] = value
	for len(s.order) > s.maxConversations {
		delete(s.values, s.order[0])
		s.order = s.order[1:]
	}
}

// field digests the whole text and keeps a bounded, owned copy.
func field(text string, maxText int) Message {
	return Message{
		Digest:    digestOf(text),
		Bytes:     len(text),
		Text:      bounded(text, maxText, maxText),
		Truncated: len(text) > maxText,
	}
}

// bounded retains an owned, bounded UTF-8 string. Cloning is essential:
// retaining a short slice must not pin a multi-megabyte tool result in memory.
func bounded(s string, limit, maxText int) string {
	if limit > maxText {
		limit = maxText
	}
	if limit <= 0 {
		return ""
	}
	if len(s) > limit {
		s = s[:limit]
	}
	if !utf8.ValidString(s) {
		s = strings.ToValidUTF8(s, "")
	}
	return strings.Clone(s)
}

// digestOf is the comparison key for one piece of the request.
func digestOf(parts ...string) string {
	h := sha256.New()
	for _, p := range parts {
		// A length prefix keeps two parts from colliding by concatenation.
		h.Write([]byte{byte(len(p) >> 24), byte(len(p) >> 16), byte(len(p) >> 8), byte(len(p))})
		h.Write([]byte(p))
	}
	return hex.EncodeToString(h.Sum(nil)[:16])
}

// Divergence reports differences in the retained host projection. Differences
// may explain cache misses, but matching fields do not establish cache hits.
type Divergence struct {
	// SystemChanged and ToolsChanged report whether the fixed prologue moved.
	// Either one invalidates the reuse of the entire message list.
	SystemChanged bool
	ToolsChanged  bool
	// AppendOnly reports that the later call's messages start with exactly the
	// earlier call's messages, which is the reusable case.
	AppendOnly bool
	// FirstDivergentMessage is the index of the first message that differs, or
	// -1 when none does within the shared length.
	FirstDivergentMessage int
	// PrefixMessages is how many leading messages are identical.
	PrefixMessages int
	// AddedMessages is how many messages the later call appended.
	AddedMessages int
}

// Compare reports where prev and next first differ.
func Compare(prev, next Call) Divergence {
	out := Divergence{
		SystemChanged:         prev.System.Digest != next.System.Digest,
		ToolsChanged:          prev.Tools.Digest != next.Tools.Digest,
		FirstDivergentMessage: -1,
	}
	shared := min(len(prev.Messages), len(next.Messages))
	for i := 0; i < shared; i++ {
		if prev.Messages[i].Digest != next.Messages[i].Digest {
			out.FirstDivergentMessage = i
			break
		}
		out.PrefixMessages++
	}
	out.AddedMessages = len(next.Messages) - len(prev.Messages)
	out.AppendOnly = out.FirstDivergentMessage < 0 && len(next.Messages) >= len(prev.Messages)
	return out
}

// ReusablePrefix counts matching leading messages when the prologue is stable.
// It is a candidate prefix, not a provider cache-hit measurement.
func ReusablePrefix(d Divergence) int {
	if d.SystemChanged || d.ToolsChanged {
		// The prologue leads every message, so it cannot be reused past it.
		return 0
	}
	return d.PrefixMessages
}
