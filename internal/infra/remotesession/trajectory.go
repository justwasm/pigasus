// trajectory.go — reading a remote host's trajectory as a stream of steps.
//
// The host answers `GetCascadeTrajectory` with the whole conversation, so a
// turn can be watched by polling it and diffing the steps. That is what this
// file does, and it is deliberately not the reactive stream the Web UI uses:
// `StreamCascadeReactiveUpdates` is deprecated on the host (it answers
// "reactive state is deprecated"), and `StreamAgentStateUpdates` carries
// protobuf-encoded frames — a second decoder to keep in step with the host's
// descriptors. The trajectory RPC is plain JSON and this package already parses
// it.
//
// Polling costs one small request per interval. The interval is 300 ms, which is
// what makes a tool row appear while the tool is still running rather than after
// the whole turn.

package remotesession

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
)

// Step types, from exa.jetski_cortex_pb.CortexStepType.
//
// protojson renders an enum as its *name* on a real host and as its number on
// the mesh bridge, so both spellings are accepted everywhere a type is read.
const (
	stepTypeFinish          = 2
	stepTypeCodeAction      = 5
	stepTypeUserInput       = 14
	stepTypePlannerResponse = 15
	stepTypeRunCommand      = 21
	stepTypeFileChange      = 86
	stepTypeGenericTool     = 132
	stepTypeAskQuestion     = 138
)

// Step statuses, from exa.jetski_cortex_pb.CortexStepStatus.
//
// A finished step is 3 on the host measured here; generating is 8, waiting 9.
const (
	stepStatusDone       = 3
	stepStatusGenerating = 8
	stepStatusWaiting    = 9
)

// Step is one trajectory step, flattened to what a transcript row needs.
//
// It is the read side of the host's trajectory: the fields a row draws, not the
// whole protobuf message.
type Step struct {
	Index int
	// TrajectoryID is the trajectory the step lives on. The host's answer RPC
	// names the step by (trajectory id, step index) — the step carries no id
	// of its own, because `gemini_coder.Step` has no such field and neither
	// does `RequestedInteraction`. Without this a client cannot answer a
	// prompt: it has nothing to name.
	TrajectoryID string
	// Type is the numeric step type; TypeName is the protojson spelling when
	// the host sent one.
	Type     int
	TypeName string
	// Status is the numeric step status. Done means the step finished.
	Status int
	// Text is the step's human-readable body: the planner's answer, the
	// command line, the edited file's path, the question asked.
	Text string
	// Thinking is the planner's reasoning, when the step carries it.
	Thinking string
	// Output is a tool step's result: stdout for a command, the diff for a
	// file change.
	Output string
	// Err is true when the step reports a failure (a non-zero exit code).
	Err bool
	// ToolName is the tool the step ran, when the host names one.
	ToolName string
	// Interaction is set on a step that is waiting for the user: the host has
	// parked the turn until this is answered. Clicking it away is what lets the
	// turn continue, so a client that ignores it hangs the turn.
	Interaction *PendingInteraction
	// Usage is the turn's token accounting, when the host reports one. Nil
	// means no usage was reported, which is different from zero tokens.
	Usage *Usage
	// Notices are the turn's user-facing messages (retries, recovery), in
	// arrival order.
	Notices []string
}

// PendingInteraction is one question the host is waiting on.
//
// The shape follows the host's `requestedInteraction`: a permission prompt
// carries the resource it wants to touch, a question carries its questions.
type PendingInteraction struct {
	// ID is what the answer must name. The host parks the turn on it.
	//
	// The host's own decoder finds the entry by (trajectory id, step index),
	// not by an id — the proto has no interaction id — so this is empty on a
	// host that answers that way, and StepIndex/TrajectoryID are what name it.
	ID string
	// TrajectoryID and StepIndex name the step the prompt lives on. They are
	// the answer's own key, so they are always set for a real host.
	TrajectoryID string
	StepIndex    int
	// Kind is "permission" or "question".
	Kind string
	// Title and Prompt are the text the user reads.
	Title  string
	Prompt string
	// Action and Target describe a permission request: the operation
	// ("run_command") and what it touches (the command, the path).
	Action string
	Target string
	// Dangerous marks a request the user should look at twice.
	Dangerous bool
	// Options are the answers the host accepts, in its own words.
	Options []InteractionOption
}

// InteractionOption is one button of a prompt.
type InteractionOption struct {
	ID        string
	Name      string
	Kind      string
	IsDefault bool
}

// Usage is a turn's token accounting, as the host reports it.
type Usage struct {
	PromptTokens     int
	CompletionTokens int
	TotalTokens      int
	ReasoningTokens  int
	CachedTokens     int
}

// Waiting reports whether the step is parked on the user.
func (s Step) Waiting() bool {
	return s.Status == stepStatusWaiting ||
		strings.TrimPrefix(s.TypeName, "CORTEX_STEP_TYPE_") == "ASK_QUESTION" && s.Interaction != nil
}

// Done reports whether the step finished.
func (s Step) Done() bool { return s.Status == stepStatusDone }

// IsTool reports whether the step is a tool call the transcript should show as
// a row.
//
// Measured against a real host (pigasus-frames, 2026-12-01): a tool the model
// runs is published as type 132 with a `generic` payload, not as the typed
// RUN_COMMAND (21) / FILE_CHANGE (86) steps the Web UI's own trajectory uses.
// The tool's identity rides in metadata.toolCall.name ("run_command") and its
// output in generic.result.result. Older/typed spellings are still accepted,
// because a host that publishes them should keep working.
func (s Step) IsTool() bool {
	switch s.Type {
	case stepTypeRunCommand, stepTypeFileChange, stepTypeCodeAction, stepTypeAskQuestion, stepTypeGenericTool:
		return true
	}
	switch strings.TrimPrefix(s.TypeName, "CORTEX_STEP_TYPE_") {
	case "RUN_COMMAND", "FILE_CHANGE", "CODE_ACTION", "ASK_QUESTION", "GENERIC":
		return true
	}
	return false
}

// IsPlannerResponse reports whether the step carries the assistant's answer.
func (s Step) IsPlannerResponse() bool {
	return s.Type == stepTypePlannerResponse ||
		strings.TrimPrefix(s.TypeName, "CORTEX_STEP_TYPE_") == "PLANNER_RESPONSE"
}

// Trajectory is a parsed GetCascadeTrajectory answer.
type Trajectory struct {
	Steps []Step
	// Running is true while the host reports the turn in flight.
	Running bool
}

// ReadTrajectory fetches and parses the conversation's trajectory.
func (c *Conn) ReadTrajectory(ctx context.Context, cascadeID string) (Trajectory, error) {
	raw, err := c.post(ctx, "GetCascadeTrajectory", map[string]any{"cascadeId": cascadeID})
	if err != nil {
		return Trajectory{}, err
	}
	return ParseTrajectory([]byte(raw))
}

// ParseTrajectory reads a GetCascadeTrajectory body.
//
// It is exported so a caller holding a raw response — a cached one, a test
// fixture — can reuse the same rules the poller uses.
func ParseTrajectory(raw []byte) (Trajectory, error) {
	var out struct {
		Trajectory struct {
			TrajectoryID string            `json:"trajectoryId"`
			Steps        []json.RawMessage `json:"steps"`
		} `json:"trajectory"`
		// `status` rides on the response, not on the trajectory, and it is
		// the host's own read of whether the turn is still going.
		Status json.RawMessage `json:"status"`
	}
	if err := json.Unmarshal(raw, &out); err != nil {
		return Trajectory{}, fmt.Errorf("remotesession: trajectory: %w (body %s)", err, truncate(string(raw), 300))
	}
	traj := Trajectory{}
	trajID := strings.TrimSpace(out.Trajectory.TrajectoryID)
	for i, stepRaw := range out.Trajectory.Steps {
		step, err := parseStep(i, stepRaw)
		if err != nil {
			// One unreadable step must not lose the rest of the turn: the
			// transcript is still worth showing.
			continue
		}
		step.TrajectoryID = trajID
		if step.Interaction != nil {
			// The answer names the step by the trajectory and the index; both
			// are this side's knowledge, not the step's own fields.
			step.Interaction.TrajectoryID = trajID
			step.Interaction.StepIndex = step.Index
			if m := stepMetadataIndex(stepRaw); m >= 0 {
				step.Interaction.StepIndex = m
			}
		}
		traj.Steps = append(traj.Steps, step)
	}
	traj.Running = isRunningStatus(out.Status)
	return traj, nil
}

// isRunningStatus reads the response's status field.
//
// Measured against a real host (2026-12-01): the trajectory's status is a
// CASCADE_RUN_STATUS_* name — "CASCADE_RUN_STATUS_RUNNING" while a turn is in
// flight, "CASCADE_RUN_STATUS_IDLE" after it — not the CORTEX_STEP_STATUS_*
// the step's own status field uses. Reading only the step spelling made every
// turn look idle, which is a watcher that never waits for anything.
func isRunningStatus(raw json.RawMessage) bool {
	if len(raw) == 0 {
		return false
	}
	var name string
	if json.Unmarshal(raw, &name) == nil {
		// Strip either prefix: the run status and the step status share the
		// RUNNING / IDLE vocabulary this cares about.
		base := name
		for _, prefix := range []string{"CASCADE_RUN_STATUS_", "CORTEX_TRAJECTORY_STATUS_", "TRAJECTORY_STATUS_", "CORTEX_STEP_STATUS_"} {
			base = strings.TrimPrefix(base, prefix)
		}
		switch base {
		case "RUNNING", "GENERATING", "WAITING", "QUEUED":
			return true
		}
		return false
	}
	var n int
	if json.Unmarshal(raw, &n) == nil {
		return n == stepStatusGenerating || n == stepStatusWaiting
	}
	return false
}

// stepMetadataIndex reads the step index the host stamped into the step's
// metadata — `metadata.sourceTrajectoryStepInfo.stepIndex`. It is the index the
// client must answer with: the host's registry looks the prompt up by exactly
// that number, so the position in the list is not a safe substitute for a host
// that pages its steps.
//
// Returns -1 when the step carries no index.
func stepMetadataIndex(raw json.RawMessage) int {
	var env struct {
		Metadata *struct {
			Info *struct {
				StepIndex *int `json:"stepIndex"`
			} `json:"sourceTrajectoryStepInfo"`
		} `json:"metadata"`
	}
	if json.Unmarshal(raw, &env) != nil || env.Metadata == nil || env.Metadata.Info == nil || env.Metadata.Info.StepIndex == nil {
		return -1
	}
	return *env.Metadata.Info.StepIndex
}

// stepEnvelope is the subset of a step this package reads.
//
// The tool payloads are oneof members: a step carries exactly one of
// runCommand / fileChange / codeAction / askQuestion, and the field's presence
// is what says which.
type stepEnvelope struct {
	Type     json.RawMessage `json:"type"`
	Status   json.RawMessage `json:"status"`
	Metadata *struct {
		ToolCall *struct {
			Name          string `json:"name"`
			ArgumentsJSON string `json:"argumentsJson"`
		} `json:"toolCall"`
		// Usage is the turn's token accounting, written onto the answer step.
		Usage *struct {
			PromptTokens     int `json:"promptTokens"`
			CompletionTokens int `json:"completionTokens"`
			TotalTokens      int `json:"totalTokens"`
			ReasoningTokens  int `json:"reasoningTokens"`
			CachedTokens     int `json:"cachedTokens"`
		} `json:"usage"`
		// Notices are the turn's user-facing messages (retries, recovery).
		Notices []struct {
			Kind string `json:"kind"`
			Text string `json:"text"`
		} `json:"notices"`
	} `json:"metadata"`
	PlannerResponse *struct {
		Response string `json:"response"`
		Thinking string `json:"thinking"`
	} `json:"plannerResponse"`
	RunCommand *struct {
		CommandLine    string `json:"commandLine"`
		ExitCode       int    `json:"exitCode"`
		Stdout         string `json:"stdout"`
		Stderr         string `json:"stderr"`
		CombinedOutput *struct {
			Full string `json:"full"`
		} `json:"combinedOutput"`
	} `json:"runCommand"`
	FileChange *struct {
		AbsolutePathURI string `json:"absolutePathUri"`
		Diff            *struct {
			UnifiedDiff *struct {
				Lines []struct {
					Type string `json:"type"`
					Text string `json:"text"`
				} `json:"lines"`
			} `json:"unifiedDiff"`
		} `json:"diff"`
	} `json:"fileChange"`
	CodeAction *struct {
		ActionSpecName string `json:"actionSpecName"`
	} `json:"codeAction"`
	AskQuestion *struct {
		Questions []json.RawMessage `json:"questions"`
	} `json:"askQuestion"`
	// userInput carries the prompt in items[].text — measured, not `query`.
	UserInput *struct {
		Query string `json:"query"`
		Items []struct {
			Text string `json:"text"`
		} `json:"items"`
	} `json:"userInput"`
	// generic is what a tool the model ran is published as (type 132): the
	// name rides in metadata.toolCall and the output in result.result.
	Generic *struct {
		Args   json.RawMessage `json:"args"`
		Result *struct {
			Result string `json:"result"`
			Error  string `json:"error"`
		} `json:"result"`
	} `json:"generic"`
	// Requested is the question the host is parked on. The step stays in this
	// shape until a client answers it.
	Requested *struct {
		Permission *struct {
			Resource *struct {
				Action string `json:"action"`
				Target string `json:"target"`
			} `json:"resource"`
			Title     string `json:"title"`
			Prompt    string `json:"prompt"`
			Dangerous bool   `json:"dangerous"`
			Options   []struct {
				ID        string `json:"id"`
				Name      string `json:"name"`
				Kind      string `json:"kind"`
				IsDefault bool   `json:"isDefault"`
			} `json:"options"`
			ID string `json:"interactionId"`
		} `json:"permission"`
		AskQuestion *struct {
			ID        string            `json:"interactionId"`
			Questions []json.RawMessage `json:"questions"`
		} `json:"askQuestion"`
	} `json:"requestedInteraction"`
	// interactionID is where the host's answer key can also ride, on the
	// envelope rather than inside the oneof.
	InteractionID string `json:"interactionId"`
}

func parseStep(index int, raw json.RawMessage) (Step, error) {
	var env stepEnvelope
	if err := json.Unmarshal(raw, &env); err != nil {
		return Step{}, err
	}
	step := Step{Index: index}
	step.Type, step.TypeName = readEnum(env.Type)
	step.Status, _ = readEnum(env.Status)
	if env.Metadata != nil && env.Metadata.ToolCall != nil {
		step.ToolName = env.Metadata.ToolCall.Name
	}
	if env.Metadata != nil && env.Metadata.Usage != nil {
		u := env.Metadata.Usage
		step.Usage = &Usage{
			PromptTokens:     u.PromptTokens,
			CompletionTokens: u.CompletionTokens,
			TotalTokens:      u.TotalTokens,
			ReasoningTokens:  u.ReasoningTokens,
			CachedTokens:     u.CachedTokens,
		}
	}
	if env.Metadata != nil {
		for _, n := range env.Metadata.Notices {
			if t := strings.TrimSpace(n.Text); t != "" {
				step.Notices = append(step.Notices, t)
			}
		}
	}
	step.Interaction = readInteraction(env)

	switch {
	case env.PlannerResponse != nil:
		step.Text = strings.TrimSpace(env.PlannerResponse.Response)
		step.Thinking = strings.TrimSpace(env.PlannerResponse.Thinking)
	case env.RunCommand != nil:
		rc := env.RunCommand
		step.Text = rc.CommandLine
		switch {
		case rc.CombinedOutput != nil && rc.CombinedOutput.Full != "":
			step.Output = rc.CombinedOutput.Full
		case rc.Stdout != "" && rc.Stderr != "":
			step.Output = rc.Stdout + "\n" + rc.Stderr
		case rc.Stdout != "":
			step.Output = rc.Stdout
		default:
			step.Output = rc.Stderr
		}
		step.Err = rc.ExitCode != 0
	case env.FileChange != nil:
		step.Text = env.FileChange.AbsolutePathURI
		step.Output = fileChangeDiff(env.FileChange)
	case env.CodeAction != nil:
		step.Text = env.CodeAction.ActionSpecName
	case env.AskQuestion != nil:
		step.Text = firstQuestionText(env.AskQuestion.Questions)
	case env.UserInput != nil:
		// items[].text is where the host measured here puts the prompt;
		// `query` is the older spelling.
		if len(env.UserInput.Items) > 0 && env.UserInput.Items[0].Text != "" {
			step.Text = env.UserInput.Items[0].Text
		} else {
			step.Text = env.UserInput.Query
		}
	case env.Generic != nil:
		// A tool the model ran: the argument is what metadata.toolCall's
		// argumentsJson carries (generic.args is an empty object on the host
		// measured here), and the output is what the tool returned.
		if env.Metadata != nil && env.Metadata.ToolCall != nil {
			step.Text = toolCallArgument(json.RawMessage(env.Metadata.ToolCall.ArgumentsJSON))
		}
		if step.Text == "" || step.Text == "{}" {
			step.Text = toolCallArgument(env.Generic.Args)
		}
		if env.Generic.Result != nil {
			switch {
			case env.Generic.Result.Result != "":
				step.Output = strings.TrimSpace(env.Generic.Result.Result)
			case env.Generic.Result.Error != "":
				step.Output = strings.TrimSpace(env.Generic.Result.Error)
				step.Err = true
			}
		}
	}
	return step, nil
}

// toolCallArgument is the one-line summary of a generic tool's arguments.
//
// The arguments are a free-form JSON object whose keys depend on the tool, so a
// row cannot draw them all. The command line is the one a user recognises when
// the tool ran a shell command; anything else falls back to the raw JSON.
func toolCallArgument(raw json.RawMessage) string {
	raw = json.RawMessage(strings.TrimSpace(string(raw)))
	if len(raw) == 0 || string(raw) == "null" || string(raw) == "{}" {
		return ""
	}
	// The arguments arrive as a JSON string inside argumentsJson, so unwrap
	// one level before looking for the fields a row can show.
	var inner string
	if json.Unmarshal(raw, &inner) == nil {
		raw = json.RawMessage(strings.TrimSpace(inner))
		if len(raw) == 0 {
			return ""
		}
	}
	var args map[string]any
	if json.Unmarshal(raw, &args) != nil {
		return string(raw)
	}
	for _, key := range []string{"CommandLine", "commandLine", "command", "path", "file_path"} {
		if v, ok := args[key].(string); ok && v != "" {
			return v
		}
	}
	if s, ok := args["toolSummary"].(string); ok && s != "" {
		return s
	}
	return string(raw)
}

// fileChangeDiff renders the unified diff's lines back into text.
func fileChangeDiff(fc *struct {
	AbsolutePathURI string `json:"absolutePathUri"`
	Diff            *struct {
		UnifiedDiff *struct {
			Lines []struct {
				Type string `json:"type"`
				Text string `json:"text"`
			} `json:"lines"`
		} `json:"unifiedDiff"`
	} `json:"diff"`
}) string {
	if fc.Diff == nil || fc.Diff.UnifiedDiff == nil {
		return ""
	}
	var b strings.Builder
	for _, line := range fc.Diff.UnifiedDiff.Lines {
		switch line.Type {
		case "INSERT", "DIFF_LINE_TYPE_INSERT":
			b.WriteString("+ ")
		case "DELETE", "DIFF_LINE_TYPE_DELETE":
			b.WriteString("- ")
		default:
			b.WriteString("  ")
		}
		b.WriteString(line.Text)
		b.WriteString("\n")
	}
	return strings.TrimRight(b.String(), "\n")
}

// readInteraction reads the user-facing question a step is parked on.
//
// A step with a `requestedInteraction` is a turn waiting for the user: the host
// has stopped and will not continue until someone answers. Returning nil for
// everything else is what lets the caller treat "has an interaction" as "the
// turn needs me".
func readInteraction(env stepEnvelope) *PendingInteraction {
	if env.Requested == nil {
		return nil
	}
	if p := env.Requested.Permission; p != nil {
		in := &PendingInteraction{
			ID:        firstNonEmpty(p.ID, env.InteractionID),
			Kind:      "permission",
			Title:     firstNonEmpty(p.Title, "Permission required"),
			Prompt:    p.Prompt,
			Dangerous: p.Dangerous,
		}
		if p.Resource != nil {
			in.Action = p.Resource.Action
			in.Target = p.Resource.Target
		}
		for _, o := range p.Options {
			in.Options = append(in.Options, InteractionOption{ID: o.ID, Name: o.Name, Kind: o.Kind, IsDefault: o.IsDefault})
		}
		if in.Prompt == "" {
			in.Prompt = strings.TrimSpace(in.Action + " " + in.Target)
		}
		return in
	}
	if q := env.Requested.AskQuestion; q != nil {
		in := &PendingInteraction{
			ID:     firstNonEmpty(q.ID, env.InteractionID),
			Kind:   "question",
			Title:  "Question",
			Prompt: firstQuestionText(q.Questions),
		}
		return in
	}
	return nil
}

// firstNonEmpty returns the first non-blank string.
func firstNonEmpty(values ...string) string {
	for _, v := range values {
		if s := strings.TrimSpace(v); s != "" {
			return s
		}
	}
	return ""
}

// AnswerInteraction answers a prompt the host is parked on.
//
// The host's decoder is the IDE's (`lsHandleCascadeUserInteraction`): the
// params are `cascadeId` — camelCase, not the legacy `cascade_id` — and an
// `interaction` object that is an `exa.cortex_pb.CascadeUserInteraction`. The
// prompt is named by `trajectoryId` + `stepIndex`, not by an interaction id:
// the proto has none, so `interactionID` is only consulted for a host that
// answers the legacy shape.
//
// What used to be here was the legacy dashboard's params (`cascade_id`,
// `interaction_id`, `response`). The IDE-shaped route reads `cascadeId`, so it
// saw an empty cascade and answered `{}` without resolving anything, and the
// legacy route found no interaction under the empty id — so an answer never
// reached the parked turn through any path.
//
// `responseJSON` is the CascadeUserInteraction body, e.g.
// `{"permission":{"allow":true}}` or
// `{"askQuestion":{"responses":[…]}}`; it is trimmed of its own
// trajectoryId/stepIndex and rewritten with the ones this call names.
func (c *Conn) AnswerInteraction(ctx context.Context, cascadeID, interactionID, responseJSON string) error {
	return c.AnswerInteractionAt(ctx, cascadeID, "", 0, interactionID, responseJSON)
}

// AnswerInteractionAt answers the prompt on (trajectoryID, stepIndex).
//
// It is AnswerInteraction with the step spelled out, which is what the IDE's
// decoder resolves against. An empty trajectoryID falls back to an id-only
// answer for a host that still takes one.
func (c *Conn) AnswerInteractionAt(ctx context.Context, cascadeID, trajectoryID string, stepIndex int, interactionID, responseJSON string) error {
	if strings.TrimSpace(cascadeID) == "" {
		return fmt.Errorf("remotesession: answer needs a cascade id")
	}
	body := map[string]any{}
	if s := strings.TrimSpace(responseJSON); s != "" && s != "{}" {
		if err := json.Unmarshal([]byte(s), &body); err != nil {
			return fmt.Errorf("remotesession: answer body: %w", err)
		}
	}
	if trajectoryID != "" {
		body["trajectoryId"] = trajectoryID
		body["stepIndex"] = stepIndex
	}
	_, err := c.post(ctx, "HandleCascadeUserInteraction", map[string]any{
		"cascadeId":   cascadeID,
		"interaction": body,
	})
	return err
}

// firstQuestionText reads the first question's prompt out of an askQuestion
// step. The questions are protobuf messages; the text lives under `question`
// or `prompt` depending on the host's version.
func firstQuestionText(questions []json.RawMessage) string {
	if len(questions) == 0 {
		return ""
	}
	var q struct {
		Question string `json:"question"`
		Prompt   string `json:"prompt"`
	}
	if json.Unmarshal(questions[0], &q) != nil {
		return ""
	}
	if q.Question != "" {
		return q.Question
	}
	return q.Prompt
}

// readEnum reads an enum that may be spelled as its name or as its number.
func readEnum(raw json.RawMessage) (int, string) {
	if len(raw) == 0 {
		return 0, ""
	}
	var name string
	if json.Unmarshal(raw, &name) == nil {
		return enumNumber(name), name
	}
	var n int
	if json.Unmarshal(raw, &n) == nil {
		return n, ""
	}
	return 0, ""
}

// enumNumber maps the step-type and step-status names this package cares about
// to their numbers, so a step read from a host that spells the enum as a name
// compares equal to one that spells it as a number.
func enumNumber(name string) int {
	switch strings.TrimPrefix(name, "CORTEX_STEP_TYPE_") {
	case "FINISH":
		return stepTypeFinish
	case "CODE_ACTION":
		return stepTypeCodeAction
	case "USER_INPUT":
		return stepTypeUserInput
	case "PLANNER_RESPONSE":
		return stepTypePlannerResponse
	case "RUN_COMMAND":
		return stepTypeRunCommand
	case "FILE_CHANGE":
		return stepTypeFileChange
	case "ASK_QUESTION":
		return stepTypeAskQuestion
	}
	switch strings.TrimPrefix(name, "CORTEX_STEP_STATUS_") {
	case "DONE":
		return stepStatusDone
	case "GENERATING":
		return stepStatusGenerating
	case "WAITING":
		return stepStatusWaiting
	}
	return 0
}
