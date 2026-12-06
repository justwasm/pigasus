package settings

import (
	"encoding/json"
	"os"
	"path/filepath"
	"runtime"
	"strings"

	"github.com/justwasm/pigasus/internal/core/confhome"
)

// PluginControls mirrors the `pluginControls` section of managed admin_settings.json.
type PluginControls struct {
	PluginsDisabled     bool `json:"pluginsDisabled"`
	MarketplaceDisabled bool `json:"marketplaceDisabled"`
}

// AdminSettingsPath returns the managed admin_settings.json path for the current OS,
// or $ANTIGRAVITY_ADMIN_SETTINGS when set.
func AdminSettingsPath() string {
	if p := strings.TrimSpace(os.Getenv("ANTIGRAVITY_ADMIN_SETTINGS")); p != "" {
		return p
	}
	switch runtime.GOOS {
	case "darwin":
		return "/Library/Application Support/Antigravity/admin_settings.json"
	case "linux":
		return "/etc/antigravity/admin_settings.json"
	default:
		return ""
	}
}

// adminCandidatePaths returns the managed admin_settings.json paths in
// precedence order: the OS location (or $ANTIGRAVITY_ADMIN_SETTINGS), then the
// per-user location the onboarding wizard writes.
func adminCandidatePaths() []string {
	candidates := []string{}
	if p := AdminSettingsPath(); p != "" {
		candidates = append(candidates, p)
	}
	if home := strings.TrimSpace(os.Getenv("HOME")); home != "" {
		candidates = append(candidates, filepath.Join(home, ".antigravity", "admin_settings.json"))
	}
	return candidates
}

// ReadAdminSection returns the raw value of one member of the managed
// admin_settings.json.
//
// It is the generic reader for organization-managed policy that is not plugin
// controls: the hooks runtime uses it for the `hooks` section, which is the
// organization's required hooks and the one source the reference treats as
// fail-closed even when a user or workspace hook fails open.
//
// The first readable file that carries the member wins. A missing file or a
// missing member returns ok=false, which means "the organization requires
// nothing of this kind".
func ReadAdminSection(key string) (json.RawMessage, bool) {
	for _, p := range adminCandidatePaths() {
		raw, err := os.ReadFile(p)
		if err != nil {
			continue
		}
		raw = confhome.StripBOM(raw)
		var doc map[string]json.RawMessage
		if err := json.Unmarshal(raw, &doc); err != nil {
			continue
		}
		if value, ok := doc[key]; ok {
			return value, true
		}
	}
	return nil, false
}

// ReadAdminPluginControls reads pluginControls from managed admin_settings.json.
// Missing or unreadable files return zero-value PluginControls (nothing disabled).
func ReadAdminPluginControls() PluginControls {
	for _, p := range adminCandidatePaths() {
		raw, err := os.ReadFile(p)
		if err != nil {
			continue
		}
		raw = confhome.StripBOM(raw)
		var doc struct {
			PluginControls PluginControls `json:"pluginControls"`
		}
		if err := json.Unmarshal(raw, &doc); err == nil {
			return doc.PluginControls
		}
	}
	return PluginControls{}
}
