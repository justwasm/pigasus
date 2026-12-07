# Web subagent sessions

The reference web bundle already has a subagent view. It discovers children in
`JetboxSubscribeToSummaries` / `GetAllCascadeTrajectories`, groups them using
`trajectoryMetadata.parentConversationId`, and labels them using
`trajectoryMetadata.subagentSpec.typeName` and `.role`.

The host connects that view to the native runtime through
`remotecontrol.Config.Subagents` (`SubagentRuntime`). A message backend that
implements this interface is detected automatically by `NewDispatcher`.
Alternate hosts can explicitly provide the same seam alongside their backend.

`SubagentSessions` returns snapshots of actual registered children, including
idle and stopped children. It provides stable child conversation IDs, parent and
root IDs, state, workspace, timestamps and transcript steps in the existing
`gemini_coder.Step` JSON shape. It must not invent child sessions for unknown IDs.
`StopSubagent` must stop the real runtime child and retain its transcript.

Hosts can also implement `SubagentSummaryRuntime.SubagentSummaries` for the
sidebar. The web host uses this metadata-only projection so each summary frame
enumerates children once without loading their JSONL transcripts. Parent busy
flags are grouped by parent ID; absent parents are not opened or synthesized
while listing children. Full transcript restoration remains on the detail path.

The standalone web host's `remoteSubagentBackend` keeps one
`subagenttools.Registry` and task registry per parent conversation across parent
turns. The parent turn's tools receive those registries, so `invoke_subagent`,
`send_message`, `manage_subagents` and the web view share the same children.
Child output and tool steps are read from the runtime's task snapshots. The web
host's transient per-turn session closing does not discard the child registry.

The existing language-server RPCs provide the view:

- `JetboxSubscribeToSummaries` and `GetAllCascadeTrajectories` include children and
  their parent metadata. The summary stream polls for changes every 200 ms and
  emits only changed frames. Parent summaries carry `hasRunningSubagents`.
- `GetCascadeTrajectory`, `GetCascadeTrajectorySteps` and `GetUserTrajectory`
  read the child's retained transcript. A child state stream reads the same
  source, emits the initial state, then emits changed frames until canceled.
  The parent metadata in that stream is under
  `update.mainTrajectoryUpdate.metadata`, as the protobuf schema requires.
- `CancelCascadeInvocation` routes a child ID to the runtime's stop operation.
  Its `killBackgroundTasks` option also stops descendant children. Stopping a
  parent with this option stops its registered descendants as well.
- `ForceStopCascadeTree` follows real parent IDs and stops descendants before
  their parent. Its response names the sessions that were actually stopped.

The live registry is retained for the lifetime of the backend instance. After a
server restart, checkpoint metadata and JSONL transcripts restore the child list
and history, not executing actors. Checkpoints left in running/canceling state
are shown as stopped. Parent links are cycle-checked before deriving a root.

Child tools use the parent's permission policy, including Deny precedence and
Ask decisions. The web interaction host is inherited from the turn context;
Ask fails closed when no host can answer, the user dismisses the card, or the
interaction fails. A child may outlive its parent's turn without losing that
host. The corresponding actor integration test uses a scripted provider; it
asserts that the real child tool request reaches the inherited host and receives
the denial, rather than running the command.

Focused verification lives in `internal/remotecontrol/ls_subagents_test.go` and
`internal/rchost/remote_control_subagents_test.go`. The host test launches a real
native subagent actor, observes its delta in the web state stream, stops it via
the web RPC and waits for cancellation to reach the actor's provider. The wire
tests use strict protobuf decoding against the bundled frontend descriptor.
