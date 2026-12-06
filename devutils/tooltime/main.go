// Command tooltime splits one turn's wall clock into "model generating" and
// "tools executing", from the conversation's own trajectory.
//
// The question it answers: a 67 s turn with 20 tool calls — is the time in the
// model or in the tools? Without that split, raising the concurrency limit is a
// guess.
//
//	tooltime <conversation.db>
package main

import (
	"encoding/hex"
	"fmt"
	"os"
	"os/exec"
	"sort"
	"strconv"
	"strings"
	"time"
)

type step struct {
	idx      int
	kind     int
	created  time.Time
	finished time.Time
}

func main() {
	if len(os.Args) < 2 {
		fmt.Fprintln(os.Stderr, "usage: tooltime <conversation.db>")
		os.Exit(2)
	}
	steps := load(os.Args[1])
	if len(steps) == 0 {
		fmt.Println("no steps")
		return
	}

	// The turn's span: from the first step to the last.
	first, last := steps[0].created, steps[0].finished
	for _, s := range steps {
		if !s.created.IsZero() && (first.IsZero() || s.created.Before(first)) {
			first = s.created
		}
		if s.finished.After(last) {
			last = s.finished
		}
	}
	total := last.Sub(first)

	var toolWall time.Duration // summed tool durations (concurrent work double-counted)
	var spanTool time.Duration // kept only for the printed start/end
	var intervals []interval
	var toolFirst, toolLast time.Time
	toolCount := 0

	fmt.Printf("%-4s %-8s %-14s %-14s %s\n", "idx", "type", "created", "finished", "dur")
	for _, s := range steps {
		dur := ""
		if !s.created.IsZero() && !s.finished.IsZero() {
			dur = s.finished.Sub(s.created).Round(time.Millisecond).String()
		}
		fmt.Printf("%-4d %-8d %-14s %-14s %s\n", s.idx, s.kind, fmtTS(s.created), fmtTS(s.finished), dur)

		if s.kind == 132 && !s.created.IsZero() && !s.finished.IsZero() {
			toolCount++
			toolWall += s.finished.Sub(s.created)
			intervals = append(intervals, interval{s.created, s.finished})
			if toolFirst.IsZero() || s.created.Before(toolFirst) {
				toolFirst = s.created
			}
			if s.finished.After(toolLast) {
				toolLast = s.finished
			}
		}
	}
	if !toolFirst.IsZero() {
		spanTool = toolLast.Sub(toolFirst)
	}

	_ = spanTool

	// The tools' executing time is the UNION of their intervals, not
	// first-start..last-end: several batches means the model's thinking sits
	// between them, and counting that as tool time once reported 16 ms of work
	// as a 20 s tool span.
	busy := union(intervals)
	model := total - busy
	fmt.Printf("\nturn total      : %v\n", total.Round(time.Millisecond))
	fmt.Printf("tools executing : %v  (%d calls, summed work %v)\n",
		busy.Round(time.Millisecond), toolCount, toolWall.Round(time.Millisecond))
	fmt.Printf("model + overhead: %v  (%.0f%%)\n", model.Round(time.Millisecond), pct(model, total))
	if toolCount > 0 && busy > 0 {
		fmt.Printf("concurrency     : summed work is %.1fx the executing time\n",
			float64(toolWall)/float64(busy))
	}
}

func pct(v, total time.Duration) float64 {
	if total == 0 {
		return 0
	}
	return 100 * float64(v) / float64(total)
}

func fmtTS(t time.Time) string {
	if t.IsZero() {
		return "—"
	}
	return t.Format("15:04:05.000")
}

func load(path string) []step {
	cmd := exec.Command("sqlite3", path,
		`select idx||'|'||step_type||'|'||hex(metadata) from steps order by idx;`)
	raw, err := cmd.Output()
	if err != nil {
		panic(err)
	}
	var out []step
	for _, line := range strings.Split(strings.TrimSpace(string(raw)), "\n") {
		parts := strings.SplitN(strings.TrimSpace(line), "|", 3)
		if len(parts) != 3 {
			continue
		}
		idx, _ := strconv.Atoi(parts[0])
		kind, _ := strconv.Atoi(parts[1])
		meta, err := hex.DecodeString(parts[2])
		if err != nil {
			continue
		}
		s := step{idx: idx, kind: kind}
		s.created, s.finished = decodeTimestamps(meta)
		out = append(out, s)
	}
	return out
}

// decodeTimestamps walks a StepHeaderMetadata protobuf: field 1 createdAt,
// field 2 completedAt, each a google.protobuf.Timestamp.
func decodeTimestamps(b []byte) (created, finished time.Time) {
	i := 0
	for i < len(b) {
		tag, n := readVarint(b[i:])
		if n == 0 {
			return
		}
		i += n
		field, wt := tag>>3, tag&7
		switch wt {
		case 2:
			ln, m := readVarint(b[i:])
			if m == 0 {
				return
			}
			i += m
			l := int(ln)
			if i+l > len(b) {
				return
			}
			sub := b[i : i+l]
			i += l
			switch field {
			case 1:
				created = parseTimestamp(sub)
			case 2:
				finished = parseTimestamp(sub)
			}
		case 0:
			_, m := readVarint(b[i:])
			i += m
		case 1:
			i += 8
		case 5:
			i += 4
		default:
			return
		}
	}
	return
}

func parseTimestamp(b []byte) time.Time {
	var secs, nanos int64
	i := 0
	for i < len(b) {
		tag, n := readVarint(b[i:])
		if n == 0 {
			break
		}
		i += n
		field, wt := tag>>3, tag&7
		if wt != 0 {
			break
		}
		v, m := readVarint(b[i:])
		i += m
		switch field {
		case 1:
			secs = int64(v)
		case 2:
			nanos = int64(v)
		}
	}
	if secs == 0 && nanos == 0 {
		return time.Time{}
	}
	return time.Unix(secs, nanos)
}

func readVarint(b []byte) (uint64, int) {
	var v uint64
	var shift uint
	for i := 0; i < len(b); i++ {
		v |= uint64(b[i]&0x7F) << shift
		if b[i]&0x80 == 0 {
			return v, i + 1
		}
		shift += 7
		if shift > 63 {
			return 0, 0
		}
	}
	return 0, 0
}

type interval struct{ from, to time.Time }

// union is the time covered by at least one interval — overlaps counted once.
func union(iv []interval) time.Duration {
	if len(iv) == 0 {
		return 0
	}
	sort.Slice(iv, func(i, j int) bool { return iv[i].from.Before(iv[j].from) })
	spans := []interval{iv[0]}
	for _, cur := range iv[1:] {
		last := &spans[len(spans)-1]
		if cur.from.After(last.to) {
			spans = append(spans, cur)
			continue
		}
		if cur.to.After(last.to) {
			last.to = cur.to
		}
	}
	var total time.Duration
	for _, sp := range spans {
		total += sp.to.Sub(sp.from)
	}
	return total
}
