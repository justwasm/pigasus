# Web message delivery: compatibility contract

The Web composer sends `SendUserCascadeMessage` with `deliveryStrategy`:
`UNSPECIFIED=0`, `NEXT_INVOCATION=1`, `WHEN_IDLE=2`. The server owns admission
and the FIFO queue; the frontend maintains an optimistic pending-message mirror.
A message received during a running turn queues for every strategy and does
not interrupt that turn. The queue automatically drains after the turn ends.

## Queue management

- `SendAllQueuedMessages` and `DeleteQueuedUserInputStep` return gRPC
  `Unknown` / Connect HTTP 500, `code: unknown`, `message: deprecated`, without
  modifying the queue or cancelling the current turn. This replaces deliberate
  pigasus extensions which previously cancelled the current turn or deleted by
  queue index.
- `DeleteAgentMessage({messageId, recipient})` deletes a pending message by ID.
  If it is no longer pending, it returns `Unknown` with
  `failed to delete agent message: message has already been delivered and cannot be deleted`.
  It no longer reports a successful no-op after delivery.
- The separate CLI/cloud `DeleteAgentMessage` dialect still uses the legacy
  dashboard handler; it is not the Web queue RPC.

The retired RPC responses and delivered-message refusal are grounded in the
recorded reference observations and disassembly in
[cycle-322](../cycles/cycle-322-remote-control-delivery-strategy/deliverable.md#27-what-the-reference-actually-does).
The regression tests exercise internal dispatch and the actual local HTTP
transport, including HTTP status and Connect error bodies. They are not live
reference differential tests.

## Version and state limitations

The checked-in LanguageServer schema targets IDE **2.36.0**. The cycle-322
runtime observations target IDE **2.26.0 / LS 1.11.0**. Static inspection during
this correction found the locally installed IDE is **2.38.0**: its recovered
function list no longer contains `SendAllQueuedMessages`, while
`DeleteQueuedUserInputStep` still has a `deprecated` error-constructor stub. Its
scheduler also includes extra conditions beyond the old predicate. The old
contract must not be represented as proven current-version equivalence.

The old reference admission predicate is:

```text
queue = executorLoopStatus == RUNNING
     || (deliveryStrategy == WHEN_IDLE && !fullyIdle)
```

Pigasus currently has a single `running` flag and does **not** represent the full
independent executor/executable/dependent-activity states needed for the second
clause. In particular, correcting the `UNSPECIFIED` documentation does not add
that missing runtime state. Full parity for non-running-but-not-fully-idle
states remains unimplemented.

Pigasus publishes its local queue through `pendingAgentMessagesUpdate`.
The reference's message-hub pending list and its local executor queue are not
yet proven equivalent. The mocked reference's absent pending list is insufficient
reason to remove valid pending-message publication from pigasus.

An authenticated live reference comparison and a version-pinned state-machine
implementation are still required before claiming complete steer/queue parity.
