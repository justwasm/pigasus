package models

// Cache-token arithmetic shared by the provider implementations.
//
// Three wire dialects state "how much of the prompt came from cache" three
// ways, and they disagree about whether the number is a *subset* of the
// prompt total or an *addition* to it. Getting that wrong is not cosmetic:
// a cache read is real context — it occupies the window — so a prompt total
// that omits it under-reports occupancy by exactly the cached amount, and
// that is the discrepancy this file exists to remove.

// firstNonZero returns the first non-zero argument.
//
// The dialects overlap: a gateway may forward [OI]'s nested
// `prompt_tokens_details.cached_tokens`, or DeepSeek's top-level
// `prompt_cache_hit_tokens`, or both. They state the same number, so the
// first one present wins and the caller does not have to know which
// upstream produced the frame.
func firstNonZero(values ...int) int {
	for _, v := range values {
		if v != 0 {
			return v
		}
	}
	return 0
}

// AnthropicInputTokens normalises the Messages API's three input counters
// into the (occupancy, cached) pair the rest of the tree uses.
//
// Anthropic's `input_tokens` counts only the *uncached* prompt; a cache read
// and a cache write are reported beside it and are not included. All three
// occupy the context window, so occupancy is their sum. `cached` is the read
// half — the tokens the provider did not have to re-encode — which is what
// the panels show next to the reported count.
//
// This is exported because the gateway transport's Anthropic dialect needs
// the same arithmetic, and two copies of it would drift.
func AnthropicInputTokens(input, cacheRead, cacheCreation int) (occupancy, cached int) {
	return input + cacheRead + cacheCreation, cacheRead
}
