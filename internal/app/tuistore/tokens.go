package tuistore

import "sync/atomic"

// Tokens holds accumulated session token totals and last turn token counts.
//
// The cached counters are the provider's own statement about how much of the
// prompt it served from cache rather than re-encoding. They are tracked
// separately from the prompt totals because the two answer different
// questions: PromptTokens is what the window holds, CachedTokens is how much
// of that the provider did not have to bill as fresh input. A session whose
// reported prompt is far smaller than the bytes it sent is not lying — it is
// reporting a cache hit, and without this counter nothing in the tree can
// say so.
type Tokens struct {
	SessionPromptTokens      int64
	SessionCompletionTokens  int64
	SessionCachedTokens      int64
	LastTurnCompletionTokens int64
	LastTurnPromptTokens     int64
	LastTurnCachedTokens     int64
	StatusLineTickArmed      bool
}

// ResetSessionTokens zeroes session token counters.
func (s *Store) ResetSessionTokens() {
	atomic.StoreInt64(&s.SessionPromptTokens, 0)
	atomic.StoreInt64(&s.SessionCompletionTokens, 0)
	atomic.StoreInt64(&s.SessionCachedTokens, 0)
	atomic.StoreInt64(&s.LastTurnCompletionTokens, 0)
	atomic.StoreInt64(&s.LastTurnPromptTokens, 0)
	atomic.StoreInt64(&s.LastTurnCachedTokens, 0)
}
