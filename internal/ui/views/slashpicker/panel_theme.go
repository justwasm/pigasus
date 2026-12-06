package slashpicker

import (
	"strings"

	"github.com/justwasm/pigasus/internal/ui/slashcommands"
	"github.com/justwasm/pigasus/palette"
)

// themeQuery recognizes the argument after /theme while preserving multiword names.
func themeQuery(buffer []rune) (string, bool) {
	const prefix = "/theme "
	s := string(buffer)
	if !strings.HasPrefix(s, prefix) {
		return "", false
	}
	return s[len(prefix):], true
}

// filterSchemes returns sorted palette names containing the case-insensitive query.
func filterSchemes(query string) []slashcommands.Command {
	q := strings.ToLower(strings.TrimSpace(query))
	names := palette.SchemeNameList()
	out := make([]slashcommands.Command, 0, len(names))
	for _, name := range names {
		if strings.Contains(strings.ToLower(name), q) {
			out = append(out, slashcommands.Command{Name: name})
		}
	}
	return out
}
