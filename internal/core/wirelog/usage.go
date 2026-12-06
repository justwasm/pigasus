package wirelog

import (
	"encoding/json"
	"regexp"
	"strconv"
	"strings"
)

var (
	// Gemini patterns
	rePromptGemini = regexp.MustCompile(`"promptTokenCount"\s*:\s*([0-9]+)`)
	reCandGemini   = regexp.MustCompile(`"candidatesTokenCount"\s*:\s*([0-9]+)`)
	reTotalGemini  = regexp.MustCompile(`"totalTokenCount"\s*:\s*([0-9]+)`)

	// OpenAI / Anthropic patterns
	rePromptOAI   = regexp.MustCompile(`"prompt_tokens"\s*:\s*([0-9]+)`)
	reInputTokens = regexp.MustCompile(`"input_tokens"\s*:\s*([0-9]+)`)
	reUsageObject = regexp.MustCompile(`"usage"\s*:\s*`)
	reComplOAI    = regexp.MustCompile(`"(?:completion_tokens|output_tokens)"\s*:\s*([0-9]+)`)
	reTotalOAI    = regexp.MustCompile(`"total_tokens"\s*:\s*([0-9]+)`)
)

// ExtractUsage scans response body text for model token usage metadata.
// It supports Gemini (promptTokenCount / candidatesTokenCount),
// OpenAI (prompt_tokens / completion_tokens), and Anthropic (input_tokens / output_tokens).
// When multiple chunks report usage (e.g. streaming SSE), the last occurrence
// is taken, except Anthropic input/cache counts retain positive start values
// across zero placeholders in later deltas.
func ExtractUsage(body string) (promptTokens, completionTokens, totalTokens int, found bool) {
	if len(body) == 0 {
		return 0, 0, 0, false
	}
	// Limit search window to the trailing 64 KiB where usage metadata resides.
	window := body
	if len(window) > 64<<10 {
		window = window[len(window)-64<<10:]
	}

	p, okP := lastIntMatch(rePromptGemini, window)
	c, okC := lastIntMatch(reCandGemini, window)
	tot, okTot := lastIntMatch(reTotalGemini, window)

	if !okP && !okC {
		p, okP = lastIntMatch(rePromptOAI, window)
		if !okP {
			p, okP = anthropicInputUsage(window)
			if !okP {
				p, okP = lastIntMatch(reInputTokens, window)
			}
		}
		c, okC = lastIntMatch(reComplOAI, window)
		tot, okTot = lastIntMatch(reTotalOAI, window)
	}

	if !okP && !okC && !okTot {
		return 0, 0, 0, false
	}

	if !okTot && (okP || okC) {
		tot = p + c
	}
	return p, c, tot, true
}

// anthropicInputUsage replaces input/cache counts atomically, ignoring empty delta placeholders.
func anthropicInputUsage(body string) (int, bool) {
	type inputUsage struct {
		Input    int  `json:"input_tokens"`
		Read     *int `json:"cache_read_input_tokens"`
		Creation *int `json:"cache_creation_input_tokens"`
	}
	prompt, found := 0, false
	for _, loc := range reUsageObject.FindAllStringIndex(body, -1) {
		var usage inputUsage
		if json.NewDecoder(strings.NewReader(body[loc[1]:])).Decode(&usage) != nil {
			continue
		}
		found = found || usage.Read != nil || usage.Creation != nil
		total := usage.Input
		for _, count := range []*int{usage.Read, usage.Creation} {
			if count != nil {
				total += *count
			}
		}
		if total > 0 {
			prompt = total
		}
	}
	return prompt, found
}

// lastIntMatch finds the final reported count, including explicit zero.
func lastIntMatch(re *regexp.Regexp, s string) (int, bool) {
	matches := re.FindAllStringSubmatch(s, -1)
	for i := len(matches) - 1; i >= 0; i-- {
		if value, err := strconv.Atoi(matches[i][1]); err == nil {
			return value, true
		}
	}
	return 0, false
}
