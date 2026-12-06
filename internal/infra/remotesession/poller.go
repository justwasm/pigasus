// poller.go — the turn watcher: one remote turn, reported as it happens.
//
// The host runs a turn synchronously, so the client cannot learn anything from
// the send call itself. It watches the trajectory instead: poll it, diff the
// steps against the last read, and report the difference. That is what makes a
// tool row appear while the tool is still running, and what makes the answer
// grow instead of arriving in one lump.
//
// What this deliberately does not do is open the host's reactive stream.
// `StreamCascadeReactiveUpdates` answers "reactive state is deprecated", and
// `StreamAgentStateUpdates` carries protobuf frames whose descriptors this side
// would have to keep in step with the host's. The trajectory RPC is plain JSON,
// is already parsed here, and carries the same steps.

package remotesession

import (
	"context"
	"time"
)

// DefaultPollInterval is how often the watcher re-reads the trajectory.
//
// 300 ms is the compromise between a tool row that appears while the tool runs
// and a request rate the host does not notice. The reference's own Web UI is
// pushed rather than polled, so there is no measured value to copy; this one is
// chosen and written down so it can be revisited with evidence.
const DefaultPollInterval = 300 * time.Millisecond

// TurnEventKind says what a TurnEvent is.
type TurnEventKind int

const (
	// TurnEventStep is a step the watcher has not reported before.
	TurnEventStep TurnEventKind = iota
	// TurnEventDone means the turn finished. It is the last event.
	TurnEventDone
)

// TurnEvent is one thing that happened during a remote turn.
type TurnEvent struct {
	Kind TurnEventKind
	// Step is set on TurnEventStep.
	Step Step
	// Err is the turn's failure, when it failed.
	Err error
}

// WatchTurn reports a remote turn's steps as they appear.
//
// It returns immediately; the returned channel is closed when the turn is over.
// `sent` is the result of SendAsync for the same message: the watcher treats the
// send's failure as the turn's failure, because a turn that never started has
// no steps to report.
//
// The watcher stops when the turn is done, when ctx is cancelled, or when the
// send reports an error. It reports each step once, and reports a planner
// response again only when its text changed — the answer grows in place, and a
// row per poll would be a row per 300 ms.
func (c *Conn) WatchTurn(ctx context.Context, cascadeID string, sent <-chan error) <-chan TurnEvent {
	out := make(chan TurnEvent, 32)
	interval := c.pollInterval
	if interval <= 0 {
		interval = DefaultPollInterval
	}
	go func() {
		defer close(out)
		emit := func(ev TurnEvent) bool {
			select {
			case out <- ev:
				return true
			case <-ctx.Done():
				return false
			}
		}

		// reported[i] is the text last reported for step i, so a step is
		// emitted when it first appears and again only when it changes.
		reported := map[int]string{}
		// doneSeen[i] records that step i was already reported as finished,
		// so the finish is not repeated.
		doneSeen := map[int]bool{}
		// steps is the highest step count seen, so a shorter read (the host
		// re-paging) does not re-report.
		steps := 0

		ticker := time.NewTicker(interval)
		defer ticker.Stop()

		// sendErr / sendDone are filled once, by the drain below.
		var sendErr error
		sendDone := sent == nil
		// emptyReads counts consecutive reads of an empty trajectory after the
		// send returned, so a host that accepted the message and published
		// nothing still ends the watch instead of polling forever.
		emptyReads := 0

		for {
			// The send result is drained FIRST, before the trajectory is
			// judged. The two facts it carries — "the send is over" and "the
			// send failed" — are what decide whether an empty trajectory
			// means "nothing published yet" or "the turn never ran".
			//
			// Measured 2026-12-01: with the drain after the completion check,
			// a failed send (model not configured) was reported as an empty
			// turn — "the turn produced no text" — while the host's own log
			// held the real message.
			if !sendDone {
				select {
				case err, ok := <-sent:
					sendDone = true
					if ok {
						sendErr = err
					}
					if sendErr != nil {
						emit(TurnEvent{Kind: TurnEventDone, Err: sendErr})
						return
					}
				default:
				}
			}

			traj, err := c.ReadTrajectory(ctx, cascadeID)
			if err != nil {
				if ctx.Err() != nil {
					return
				}
				// A failed read is not a failed turn: the host may be busy
				// running the tool the last read reported. Keep watching.
				if c.pollLogf != nil {
					c.pollLogf("watch: read trajectory: %v", err)
				}
			} else {
				for _, step := range traj.Steps {
					text := stepSignature(step)
					if prev, seen := reported[step.Index]; seen && prev == text {
						continue
					}
					reported[step.Index] = text
					if !emit(TurnEvent{Kind: TurnEventStep, Step: step}) {
						return
					}
				}
				if n := len(traj.Steps); n > steps {
					steps = n
				}
				if c.pollLogf != nil {
					c.pollLogf("watch: %d step(s) running=%v sendDone=%v", len(traj.Steps), traj.Running, sendDone)
				}

				// The turn is over when the host says it is not running and
				// the send has returned. Requiring both is what keeps the
				// last planner response from being cut off: the send returns
				// before the trajectory settles.
				if sendDone && !traj.Running && allStepsDone(traj.Steps, doneSeen) {
					emit(TurnEvent{Kind: TurnEventDone})
					return
				}
				// A send that returned and a host that published nothing is
				// a turn that ended without text. Give it a few more
				// intervals, then end the watch rather than poll forever.
				if sendDone && len(traj.Steps) == 0 {
					emptyReads++
					if emptyReads > 5 {
						emit(TurnEvent{Kind: TurnEventDone})
						return
					}
				} else {
					emptyReads = 0
				}
			}

			select {
			case <-ctx.Done():
				return
			case <-ticker.C:
			}
		}
	}()
	return out
}

// stepSignature is what a step's report is keyed on: a step is re-emitted only
// when this changes.
func stepSignature(s Step) string {
	return s.Text + "\x00" + s.Output + "\x00" + s.Thinking + "\x00" + itoa(s.Status)
}

// allStepsDone reports whether every step has finished, recording the ones it
// has already seen finish.
//
// A turn that ends with a step still generating is a turn the host interrupted;
// waiting on it would hang the watcher, so an unfinished step does not block
// completion — the caller's turn ends either way, and the last read is what it
// shows.
func allStepsDone(steps []Step, seen map[int]bool) bool {
	for _, s := range steps {
		if s.Done() {
			seen[s.Index] = true
			continue
		}
		if seen[s.Index] {
			continue
		}
		// An unfinished step is only worth waiting for while it is the last
		// one: earlier steps are history the host already moved past.
		if s.Index == len(steps)-1 {
			return false
		}
	}
	return true
}

// sleepCtx waits for d, reporting false when ctx ended first.
func sleepCtx(ctx context.Context, d time.Duration) bool {
	t := time.NewTimer(d)
	defer t.Stop()
	select {
	case <-ctx.Done():
		return false
	case <-t.C:
		return true
	}
}

// itoa is strconv.Itoa, kept local so this file's imports stay small.
func itoa(n int) string {
	if n == 0 {
		return "0"
	}
	neg := n < 0
	if neg {
		n = -n
	}
	var buf [20]byte
	i := len(buf)
	for n > 0 {
		i--
		buf[i] = byte('0' + n%10)
		n /= 10
	}
	if neg {
		i--
		buf[i] = '-'
	}
	return string(buf[i:])
}
