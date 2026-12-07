package remotecontrol

import (
	"sync"
	"time"
	"weak"
)

const (
	// diagnosticsMaxExecutions bounds how many conversations keep execution
	// accounting at once.
	diagnosticsMaxExecutions = 32
	// diagnosticsMaxCompactions bounds the checkpoint history kept per
	// conversation; the count is reported in full.
	diagnosticsMaxCompactions = 8
)

// Turn statuses a host reports for DiagnosticsTurnEnded.
const (
	DiagnosticsTurnCompleted = "completed"
	DiagnosticsTurnFailed    = "failed"
	DiagnosticsTurnCancelled = "cancelled"
)

// DiagnosticsExecutionKind classifies one fact an execution host reports.
//
// The diagnostics surface is read-only and must never invent evidence, so a
// host reports the facts it actually observed instead of the surface deriving
// them from what happens to be routable.
type DiagnosticsExecutionKind int

const (
	// DiagnosticsTurnStarted reports that a turn began.
	DiagnosticsTurnStarted DiagnosticsExecutionKind = iota
	// DiagnosticsTurnEnded reports how a turn finished.
	DiagnosticsTurnEnded
	// DiagnosticsUsageReported reports one model call's provider usage.
	DiagnosticsUsageReported
	// DiagnosticsCompactionApplied reports a checkpoint that replaced the
	// model's context.
	DiagnosticsCompactionApplied
)

// DiagnosticsUsage is one model call's provider-reported token usage.
type DiagnosticsUsage struct {
	PromptTokens     int
	CompletionTokens int
	TotalTokens      int
	ReasoningTokens  int
	CachedTokens     int
}

func (u DiagnosticsUsage) add(o DiagnosticsUsage) DiagnosticsUsage {
	return DiagnosticsUsage{
		PromptTokens:     u.PromptTokens + o.PromptTokens,
		CompletionTokens: u.CompletionTokens + o.CompletionTokens,
		TotalTokens:      u.TotalTokens + o.TotalTokens,
		ReasoningTokens:  u.ReasoningTokens + o.ReasoningTokens,
		CachedTokens:     u.CachedTokens + o.CachedTokens,
	}
}

// DiagnosticsCompaction is one checkpoint that replaced the model's context.
type DiagnosticsCompaction struct {
	Reason       string
	TokensBefore int
	TokensAfter  int
	Model        string
}

// DiagnosticsExecution is one fact an execution host observed for a
// conversation. Only the field the Kind names is read.
type DiagnosticsExecution struct {
	Kind DiagnosticsExecutionKind
	// At is when the host observed the fact; a zero value means now.
	At time.Time
	// Status is DiagnosticsTurnEnded's terminal status.
	Status string
	// Err is DiagnosticsTurnEnded's failure, nil when the turn succeeded.
	Err error
	// Usage is DiagnosticsUsageReported's provider usage.
	Usage *DiagnosticsUsage
	// Compaction is DiagnosticsCompactionApplied's checkpoint.
	Compaction *DiagnosticsCompaction
}

type diagnosticsCompactionEvent struct {
	At time.Time
	DiagnosticsCompaction
}

// diagnosticsExecutionRecord is the bounded per-conversation accounting.
type diagnosticsExecutionRecord struct {
	turns       int
	running     bool
	startedAt   time.Time
	endedAt     time.Time
	status      string
	lastError   string
	errorAt     time.Time
	calls       int
	lastUsage   DiagnosticsUsage
	lastUsageAt time.Time
	cumulative  DiagnosticsUsage
	compactions []diagnosticsCompactionEvent
	truncated   bool
	updatedAt   time.Time
}

var diagnosticsExecutions = struct {
	sync.RWMutex
	values map[diagnosticsCaptureKey]*diagnosticsExecutionRecord
	order  []diagnosticsCaptureKey
}{values: make(map[diagnosticsCaptureKey]*diagnosticsExecutionRecord)}

// CaptureDiagnosticsExecution retains one observed execution fact.
//
// It is called from the turn path, so it takes no execution lock, allocates
// nothing on the hot path beyond the record's own growth, and never fails.
func (d *Dispatcher) CaptureDiagnosticsExecution(conversationID string, ev DiagnosticsExecution) {
	if d == nil || conversationID == "" || len(conversationID) > 256 {
		return
	}
	at := ev.At
	if at.IsZero() {
		at = time.Now().UTC()
	}
	key := diagnosticsCaptureKey{weak.Make(d), diagnosticsText(conversationID, 256)}

	diagnosticsExecutions.Lock()
	defer diagnosticsExecutions.Unlock()
	record := diagnosticsExecutions.values[key]
	if record == nil {
		diagnosticsStore(diagnosticsExecutions.values, &diagnosticsExecutions.order, key, diagnosticsMaxExecutions, &diagnosticsExecutionRecord{})
		record = diagnosticsExecutions.values[key]
	}
	switch ev.Kind {
	case DiagnosticsTurnStarted:
		record.turns++
		record.running = true
		record.startedAt = at
	case DiagnosticsTurnEnded:
		record.running = false
		record.endedAt = at
		record.status = diagnosticsText(ev.Status, 32)
		if ev.Err != nil {
			record.lastError = diagnosticsText(ev.Err.Error(), 512)
			record.errorAt = at
		}
	case DiagnosticsUsageReported:
		if ev.Usage != nil {
			record.calls++
			record.lastUsage = *ev.Usage
			record.lastUsageAt = at
			record.cumulative = record.cumulative.add(*ev.Usage)
		}
	case DiagnosticsCompactionApplied:
		if ev.Compaction != nil {
			if len(record.compactions) >= diagnosticsMaxCompactions {
				record.compactions = record.compactions[1:]
				record.truncated = true
			}
			record.compactions = append(record.compactions, diagnosticsCompactionEvent{At: at, DiagnosticsCompaction: *ev.Compaction})
		}
	}
	record.updatedAt = at
}

// diagnosticsExecution returns a copy of the conversation's accounting so a
// reader cannot race the turn that is still writing it.
func (d *Dispatcher) diagnosticsExecution(id string) (diagnosticsExecutionRecord, bool) {
	diagnosticsExecutions.RLock()
	defer diagnosticsExecutions.RUnlock()
	record := diagnosticsExecutions.values[diagnosticsCaptureKey{weak.Make(d), id}]
	if record == nil {
		return diagnosticsExecutionRecord{}, false
	}
	out := *record
	out.compactions = append([]diagnosticsCompactionEvent(nil), record.compactions...)
	return out, true
}

// diagnosticsStore records value under key, dropping records whose dispatcher
// is gone and evicting the oldest entries beyond limit.
func diagnosticsStore[T any](values map[diagnosticsCaptureKey]T, order *[]diagnosticsCaptureKey, key diagnosticsCaptureKey, limit int, value T) {
	kept := (*order)[:0]
	for _, existing := range *order {
		if existing == key || existing.dispatcher.Value() == nil {
			delete(values, existing)
			continue
		}
		kept = append(kept, existing)
	}
	*order = append(kept, key)
	values[key] = value
	for len(*order) > limit {
		delete(values, (*order)[0])
		*order = (*order)[1:]
	}
}
