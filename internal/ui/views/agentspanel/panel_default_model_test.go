package agentspanel

import (
	"strings"
	"testing"

	"github.com/charmbracelet/x/ansi"
	taskregistry "github.com/justwasm/pigasus/internal/app/task"
	"github.com/justwasm/pigasus/internal/features/models/catalog"
)

// TestAgentsPanelMissingSubagentModelUsesHydrogen checks only absent model fallback rendering.
func TestAgentsPanelMissingSubagentModelUsesHydrogen(t *testing.T) {
	header, body := BuildSubagentDetail(&taskregistry.Task{ID: "sub-missing-model", Name: "worker", Kind: taskregistry.KindSubagent}, 120, false)
	plain := ansi.Strip(strings.Join(append(header, body...), "\n"))
	if !strings.Contains(plain, catalog.DefaultModel) {
		t.Fatalf("missing subagent model rendered without active default %q:\n%s", catalog.DefaultModel, plain)
	}
}
