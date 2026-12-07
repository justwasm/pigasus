package surface

import (
	"testing"

	taskregistry "github.com/justwasm/pigasus/internal/app/task"
	"github.com/justwasm/pigasus/internal/app/tools"
	"github.com/justwasm/pigasus/internal/app/tools/shell"
	"github.com/justwasm/pigasus/internal/app/tools/tasks"
)

func TestConfigureTaskRegistryThroughUnwrap(t *testing.T) {
	reg := tools.NewRegistry()
	rc, st := &shell.RunCommand{}, &tasks.ScheduleTool{}
	mt, cs, si := &tasks.ManageTask{}, &tasks.CommandStatus{}, &tasks.SendCommandInput{}
	for _, tool := range []tools.Tool{rc, st, mt, cs, si} {
		reg.Register(&wrappedTool{inner: &wrappedTool{inner: tool}})
	}
	owner := taskregistry.New()
	ConfigureTaskRegistry(nil, owner)
	ConfigureTaskRegistry(reg, owner)
	if rc.TaskRegistry != owner || st.TaskRegistry != owner || mt.TaskRegistry != owner || cs.TaskRegistry != owner || si.TaskRegistry != owner {
		t.Fatal("registry not bound through wrappers")
	}
	ConfigureTaskRegistry(reg, nil)
	if rc.TaskRegistry != nil || st.TaskRegistry != nil || mt.TaskRegistry != nil || cs.TaskRegistry != nil || si.TaskRegistry != nil {
		t.Fatal("nil compatibility fallback not restored")
	}
}
