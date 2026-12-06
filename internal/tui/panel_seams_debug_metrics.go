package tui

import (
	"github.com/justwasm/pigasus/internal/app/session/convstore"
	"github.com/justwasm/pigasus/internal/ui/views/debugpanel"
)

// debugClientActivity counts stored response steps, not the extra thought rows
// that the Trajectory view derives from a response's thinking field.
func (m *RootModel) debugClientActivity() *debugpanel.ClientActivity {
	activity := &debugpanel.ClientActivity{}
	for _, step := range convstore.BuildSteps(m.trajectoryFacts()) {
		switch step.Type {
		case convstore.StepUserInput:
			activity.UserInputs++
		case convstore.StepModelResponse:
			activity.ModelReplies++
		}
	}
	return activity
}
