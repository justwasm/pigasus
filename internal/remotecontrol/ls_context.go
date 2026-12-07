// Package remotecontrol — ls_context.go: the conversation's earlier
// turns, replayed into the model's context.
//
// # Why the Web UI needs this
//
// The Antigravity Web UI's composer sends one message at a time. The
// message before it is not in the prompt the server receives, so a
// server that runs every turn on a fresh session answers each message
// as if it were the first one: every message is its own context.
//
// The reference's own language server does not have that problem. Its
// CascadeConfig carries `useDbTrajectory` — "load the trajectory from
// the db" — and the trajectory is the conversation's own record, so
// the model sees the earlier turns before the new prompt.
//
// 【一手】 2026-10-26: the reference's own language server answers a
// message sent into a conversation it did not start, and the
// conversation file grows by two steps — the message and the answer —
// with the earlier steps still in place. Those earlier steps are the
// context the next message is answered against.
//
// # What the clone replays
//
// The conversation store is the source of truth: the same file the
// Web UI's sidebar reads, and the same file the turn is appended to.
// Replay includes tool calls paired with their recorded results. Existing
// checkpoints supply the summary boundary; the actor's checkpoint policy
// handles capacity instead of this layer silently trimming the transcript.
package remotecontrol

import (
	"fmt"
	"strings"

	"github.com/justwasm/pigasus/internal/app/session/convstore"
	"github.com/justwasm/pigasus/internal/remotecontrol/cascades"
)

// lsConversationHistory returns the conversation's earlier turns, in
// the order the model should see them.
//
// A conversation that does not exist — the first turn of a new one —
// has no history. Read failures must surface instead of silently running
// a continuing conversation with an empty context.
func lsConversationHistory(id string) ([]cascades.HistoryTurn, error) {
	if id == "" {
		return nil, nil
	}
	path := convstore.FindConversation(id)
	if path == "" {
		return nil, nil
	}
	conv, err := convstore.LoadConversation(path)
	if err != nil {
		return nil, fmt.Errorf("load conversation history: %w", err)
	}
	if conv == nil {
		return nil, nil
	}
	turns := conv.ContextTurns()
	if len(turns) == 0 {
		return nil, nil
	}
	out := make([]cascades.HistoryTurn, 0, len(turns))
	for _, turn := range turns {
		out = append(out, cascades.HistoryTurn{Role: turn.Role, Text: turn.Text, ToolID: turn.ToolID, ToolName: turn.ToolName, ToolArgs: turn.ToolArgs})
	}
	return out, nil
}

// lsImportHistory persists the request's bootstrap snapshot once, so later
// turns (including those after a restart) do not need the same client copy.
func lsImportHistory(c *cascades.Cascade, turns []cascades.HistoryTurn) error {
	stored := make([]convstore.Step, 0, len(turns))
	for i, turn := range turns {
		kind := int64(convstore.StepUserInput)
		if strings.EqualFold(turn.Role, "assistant") {
			kind = convstore.StepModelResponse
		}
		stored = append(stored, convstore.Step{Idx: int64(i), Type: kind, Status: lsStepStatusDone, Text: turn.Text})
	}
	if err := convstore.AppendConversationSteps(c.ID, c.Workspace, stored); err != nil {
		return fmt.Errorf("store imported conversation history: %w", err)
	}
	return nil
}
