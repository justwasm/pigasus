package rchost

import (
	"net/url"
	"path/filepath"
	"sort"
	"sync"

	"github.com/justwasm/pigasus/internal/app/subagenttools"
	taskregistry "github.com/justwasm/pigasus/internal/app/task"
	"github.com/justwasm/pigasus/internal/remotecontrol"
)

type remoteSubagentOwner struct {
	registry *subagenttools.Registry
	tasks    *taskregistry.Registry
}

// remoteSubagentBackend retains the child registry across the parent's turns.
// The per-turn transport session closes after Send; its background children do not.
type remoteSubagentBackend struct {
	*remotecontrol.ActorBackend
	mu       sync.Mutex
	owners   map[string]remoteSubagentOwner
	agentDir string
}

func newRemoteSubagentBackend(opts RemoteCascadeOptions) *remoteSubagentBackend {
	b := &remoteSubagentBackend{owners: map[string]remoteSubagentOwner{}, agentDir: opts.AgentDir}
	opts.SubagentRegistry = b.owner
	b.ActorBackend = &remotecontrol.ActorBackend{SessionFactory: NewRemoteCascadeSession(opts)}
	return b
}

func (b *remoteSubagentBackend) owner(id string) (*subagenttools.Registry, *taskregistry.Registry) {
	b.mu.Lock()
	defer b.mu.Unlock()
	owner, ok := b.owners[id]
	if !ok {
		owner = remoteSubagentOwner{subagenttools.NewRegistry(id), taskregistry.New()}
		b.owners[id] = owner
	}
	return owner.registry, owner.tasks
}

func (b *remoteSubagentBackend) SubagentSessions() []remotecontrol.SubagentSession {
	return b.subagentSessions(true)
}

// SubagentSummaries projects retained children without reading their transcripts.
func (b *remoteSubagentBackend) SubagentSummaries() []remotecontrol.SubagentSession {
	return b.subagentSessions(false)
}

// subagentSessions combines persisted metadata and live state for either reader.
func (b *remoteSubagentBackend) subagentSessions(includeSteps bool) []remotecontrol.SubagentSession {
	b.mu.Lock()
	owners := make([]remoteSubagentOwner, 0, len(b.owners))
	for _, o := range b.owners {
		owners = append(owners, o)
	}
	b.mu.Unlock()
	out := b.persistedSubagentSessions(includeSteps)
	for _, owner := range owners {
		// List clones task fields under the registry lock; Get exposes a live
		// pointer that the child's actor can update while the web stream reads it.
		tasks := map[string]*taskregistry.Task{}
		for _, task := range owner.tasks.List() {
			tasks[task.ID] = task
		}
		for _, child := range owner.registry.List() {
			snap := remotecontrol.SubagentSession{ConversationID: child.ConversationID, ParentID: child.ParentID, RootID: owner.registry.ParentID(), TypeName: child.TypeName, Role: child.Role, Model: child.Model, State: child.State(), StartedAt: child.StartedAt, UpdatedAt: child.StartedAt}
			if child.Worktree != "" {
				snap.WorkspaceURI = (&url.URL{Scheme: "file", Path: child.Worktree}).String()
			}
			if task := tasks[child.ConversationID]; task != nil {
				if !task.LastActivityAt.IsZero() {
					snap.UpdatedAt = task.LastActivityAt
				}
				snap.StepCount = len(task.Steps)
				if includeSteps {
					snap.Steps = webSubagentTaskSteps(child.ConversationID, task, snap.State == subagenttools.StateRunning)
				}
			}
			if includeSteps && !child.IsRunning() {
				if steps := webSubagentTranscriptSteps(filepath.Join(child.SubDir(), child.ConversationID+".jsonl")); len(steps) > 0 {
					snap.Steps = steps
				}
			}
			out[child.ConversationID] = snap
		}
	}
	sessions := make([]remotecontrol.SubagentSession, 0, len(out))
	for id, snap := range out {
		snap.RootID = webSubagentRoot(id, out)
		sessions = append(sessions, snap)
	}
	sort.Slice(sessions, func(i, j int) bool { return sessions[i].ConversationID < sessions[j].ConversationID })
	return sessions
}

func (b *remoteSubagentBackend) StopSubagent(id string) bool {
	b.mu.Lock()
	owners := make([]remoteSubagentOwner, 0, len(b.owners))
	for _, owner := range b.owners {
		owners = append(owners, owner)
	}
	b.mu.Unlock()
	for _, owner := range owners {
		if child, ok := owner.registry.Get(id); ok {
			child.Stop()
			return true
		}
	}
	// A checkpoint has no executing actor after a restart. Recognize it as
	// an already stopped session, just as cancellation does for stored parents.
	_, ok := b.persistedSubagentSessions(false)[id]
	return ok
}
