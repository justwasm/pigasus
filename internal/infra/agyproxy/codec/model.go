package codec

import (
	"strings"

	"github.com/justwasm/pigasus/internal/features/models/catalog"
)

// NormalizeModelName maps user-friendly names or aliases to CloudCode wire IDs.
func NormalizeModelName(raw string) string {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return catalog.DefaultModelID
	}
	low := strings.ToLower(raw)
	for _, prefix := range []string{"antigravity/", "google/", "anthropic/", "openai/", "models/"} {
		if strings.HasPrefix(low, prefix) {
			low = strings.TrimPrefix(low, prefix)
		}
	}
	// Explicit retired wire IDs remain valid protocol inputs, not availability claims.
	switch low {
	case "gemini-3.8-flash":
		return "gemini-3.8-flash-high"
	case "gemini-3.8-flash-high", "gemini-3.8-flash-medium", "gemini-3.8-flash-low":
		return low
	}
	if id, ok := hydrogenModelName(low); ok {
		return id
	}
	switch {
	case strings.Contains(low, "3.1-pro") || strings.Contains(low, "3-1-pro") || strings.Contains(low, "gemini-pro"):
		if strings.Contains(low, "low") {
			return "gemini-3.1-pro-low"
		}
		return "gemini-3.1-pro-high"
	case strings.Contains(low, "2.5-pro") || strings.Contains(low, "2-5-pro"):
		return "gemini-2.5-pro"
	case strings.Contains(low, "2.5-flash") || strings.Contains(low, "2-5-flash"):
		return "gemini-2.5-flash"
	case strings.Contains(low, "flash-medium"):
		return "gemini-4-hydrogen-medium"
	case strings.Contains(low, "flash-low"):
		return "gemini-4-hydrogen-low"
	case strings.Contains(low, "flash") || strings.Contains(low, "gemini"):
		return catalog.DefaultModelID
	case strings.Contains(low, "opus"):
		return "claude-opus-4-6-thinking"
	case strings.Contains(low, "sonnet"):
		return "claude-sonnet-4-6"
	case strings.Contains(low, "gpt-oss") || strings.Contains(low, "gpt_oss"):
		return "gpt-oss-120b-medium"
	case strings.Contains(low, "gpt") || strings.Contains(low, "sol") || strings.Contains(low, "luna") || strings.Contains(low, "terra") || strings.Contains(low, "astra") || strings.Contains(low, "codex") || strings.HasPrefix(low, "o1") || strings.HasPrefix(low, "o3") || strings.HasPrefix(low, "o4") || strings.HasPrefix(low, "chatgpt"):
		return catalog.DefaultModelID
	default:
		return raw
	}
}

// hydrogenModelName accepts only existing Hydrogen tiers and keeps Sonar independent.
func hydrogenModelName(name string) (string, bool) {
	name = strings.Join(strings.Fields(strings.NewReplacer("-", " ", "(", " ", ")", " ").Replace(name)), "-")
	switch name {
	case "gemini-4-hydrogen":
		return catalog.DefaultModelID, true
	case "gemini-4-hydrogen-low", "gemini-4-hydrogen-medium", "gemini-4-hydrogen-high", "gemini-4-hydrogen-xhigh",
		"gemini-4-hydrogen-sonar", "gemini-4-hydrogen-sonar-low", "gemini-4-hydrogen-sonar-medium", "gemini-4-hydrogen-sonar-high", "gemini-4-hydrogen-sonar-xhigh":
		return name, true
	default:
		return "", false
	}
}
