# nilguard — nil-receiver guards that no test protects

A method that opens with

```go
func (s *Step) GetStatus() Status {
	if s == nil {
		return StatusUnspecified
	}
	return s.status
}
```

is asserting a rule: **a nil receiver is a valid value here**. That rule lives
in the guard and, if you are lucky, in the comment beside it. Nothing in the
test suite necessarily holds it — and if nothing does, the guard is dead code
as far as `go test` can tell, so the next person to find it "redundant" will
delete it and wait for the nil dereference.

`nilguard` measures that gap.

## Three commands, and why there are three

```text
nilguard list         [packages...]  static scan; marks guards whose package
                                     has no test that constructs a nil receiver
nilguard mutate       [packages...]  deletes each guard in turn and runs the
                                     package's tests; reports survivors
nilguard inconsistent [packages...]  find receiver types that guard most
                                     methods but not all: a forgotten guard
```

`list` and `mutate` can only see methods that **have** a guard. A method that
never had one is invisible to both, and that is where the worst defects are:
a type where eleven of twelve methods answer a nil receiver teaches callers
that nil is safe, and the twelfth panics. `inconsistent` looks for exactly
that shape, and it is how `providerpanel`'s `handleFormKey` was found — a key
delivered to a closed panel dereferenced the receiver, while every sibling
method already guarded against it.

`inconsistent` is a **candidate list, not a defect list.** It cannot know
whether a nil can reach a method; it knows only that the type's other methods
behave as if it can. Two filters keep the report readable:

- only a **dereference** counts (`recv.field`, `recv.method`). Forwarding the
  receiver as an argument (`return other.Thing(m.conv)`) cannot panic, and a
  big type's surface is mostly forwarding;
- an **unexported** method is reported only when an exported method calls it
  directly, which is the dispatch shape a nil actually travels.

Verified both ways: run against the tree before `801a86fd` it reports
`panel_keys.go:302 handleFormKey`; run after, it does not.

**`list` is a lower bound and knows it.** It looks for `(*T)(nil)` or
`*T(nil)` in the package's test files. A test that builds the nil through a
variable —

```go
var p *PendingInteractions
p.Add(&PendingInteraction{ID: "x"})
```

— is invisible to it, so `list` over-reports. In the three packages where this
tool was first used, `list` marked 66 of 68 guards as unprotected, including
guards that a test does exercise.

**`mutate` is the measurement.** One guard at a time: delete it, run the
package's tests, restore the file from the bytes read before the edit. A
survivor means the suite did not notice. That is the only signal worth acting
on.

`mutate` edits the working tree in place, so point it at a checkout nobody
else is editing. `list` is read-only and safe anywhere.

## Usage

```bash
# where is the gap?
go run ./devutils/nilguard list ./internal/remotecontrol/cascades

# what is the gap, really?
go run ./devutils/nilguard mutate ./internal/remotecontrol/cascades
```

One test run per guard, so `mutate` takes seconds per guard and is meant for
one package at a time. `mutate ./...` is refused: it would take hours.

JSON output (`-json`) carries the same fields for scripting, including the
failing test's name when the mutation was killed.

## What a survivor means

Two legitimate answers, and no third:

1. **The guard is needed** → give it a test, then the comment can shrink to one
   line because the test holds the rule.
2. **The guard is not needed** → delete it *and* the comment that justifies it.
   Leaving the comment alone is the worst outcome: it documents a rule the code
   no longer enforces.

A survivor is not automatically a bug. `Actor.finishTurn`'s nil guard may be
genuinely unreachable; the finding is that nothing says so in a form that
fails when it changes.

## Scope

Only the **leading** nil guard is examined: `if recv == nil { ... }` as the
first statement of a method body. A nil check further down inspects a field,
which is a different thing, and removing it is a different experiment.

## When the report is wrong: RootModel

The largest entry in the first full run was `internal/tui`'s `RootModel` —
79 guarded methods, 307 without. It looked like the biggest backlog in the
tree, so it was measured instead of assumed.

Every zero-argument method was called on a nil receiver: **117 of them panic.**
That is correct behaviour. `RootModel` is the TUI's root model, held by
`tea.NewProgram` for the life of the program; it is never nil in production.
The 79 guards are not a convention, they are individually motivated defensive
checks, and only **two** methods are actually reached with a nil receiver
(`enginePlan`, `recordTurnUsage`). Both have tests, and
`internal/tui/nil_scope_test.go` records the scope so a future "make
everything nil-safe" pass has to argue with a test.

The lesson for using this tool: a high guard count on a type is evidence of a
convention only when the type can actually be nil. `nilguard inconsistent`
cannot tell the difference, and neither can a reader who only looks at the
ratios. Check whether a nil is reachable before treating a miss as a defect.

## Status

First full run on this tree:

```text
nil-receiver guards: 1160
  package has a test that builds a nil receiver: 51
  no such test (candidates):                    1109
```

1,160 is the count under this tool's rule — a `== nil` comparison on the
receiver as the **first statement** of a method body. A looser grep finds
~1,600 by also counting nil checks on fields and parameters, which are a
different experiment; those are deliberately out of scope.

What has been closed so far:

| package | before | after |
|---|---|---|
| `internal/features/tools/isolation` | 4 killed / 12 survived | **16 killed / 0 survived** |
| `internal/remotecontrol/cascades` (`Expire`'s zero-deadline rule) | survived | killed |
| `internal/app/prompt/step` (the five getters) | survived | killed |

The rest of the 1,109 candidates are backlog. The largest single blocks are
`internal/tui` (100), `internal/remotecontrol` (59), `internal/language_server`
(57) and `internal/remotecontrol/cascades` (38).