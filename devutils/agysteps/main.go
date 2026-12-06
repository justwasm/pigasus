// Command agysteps decodes the timing fields out of agy's own conversation db,
// so "did agy overlap its tool calls" can be answered from bytes instead of
// guessed from wall clock.
package main

import (
	"encoding/hex"
	"fmt"
	"os"
	"os/exec"
	"strconv"
	"strings"
	"time"
)

func main() {
	if len(os.Args) < 2 {
		fmt.Fprintln(os.Stderr, "usage: agysteps <conversation.db>")
		os.Exit(2)
	}
	// No sqlite driver is vendored, so the query goes through the sqlite3 CLI
	// and only the bytes come here.
	cmd := exec.Command("sqlite3", os.Args[1],
		`select idx||'|'||hex(metadata) from steps where step_type=132 order by idx;`)
	raw, err := cmd.Output()
	if err != nil {
		panic(err)
	}

	type step struct {
		idx      int
		created  time.Time
		finished time.Time
	}
	var out []step
	for _, line := range strings.Split(strings.TrimSpace(string(raw)), "\n") {
		parts := strings.SplitN(strings.TrimSpace(line), "|", 2)
		if len(parts) != 2 {
			continue
		}
		idx, _ := strconv.Atoi(parts[0])
		meta, err := hex.DecodeString(parts[1])
		if err != nil {
			continue
		}
		st := step{idx: idx}
		st.created, st.finished = decodeTimestamps(meta)
		out = append(out, st)
	}

	fmt.Printf("%-4s %-28s %-28s %s\n", "idx", "created", "finished", "dur")
	for _, s := range out {
		dur := ""
		if !s.created.IsZero() && !s.finished.IsZero() {
			dur = s.finished.Sub(s.created).Round(time.Millisecond).String()
		}
		fmt.Printf("%-4d %-28s %-28s %s\n", s.idx, fmtTS(s.created), fmtTS(s.finished), dur)
	}

	// Overlap check: does any call start before the previous one finished?
	overlaps := 0
	for i := 1; i < len(out); i++ {
		if !out[i].created.IsZero() && !out[i-1].finished.IsZero() &&
			out[i].created.Before(out[i-1].finished) {
			overlaps++
		}
	}
	fmt.Printf("\noverlapping pairs: %d of %d\n", overlaps, max0(len(out)-1))
}

func max0(n int) int {
	if n < 0 {
		return 0
	}
	return n
}

func fmtTS(t time.Time) string {
	if t.IsZero() {
		return "—"
	}
	return t.Format("15:04:05.000")
}

// decodeTimestamps pulls two google.protobuf.Timestamp values out of a
// StepHeaderMetadata blob.
//
// The blob is a protobuf message whose field 1 (createdAt) and field 2
// (completedAt) are Timestamps — seconds (field 1) and nanos (field 2). Rather
// than depend on the generated type, this walks the wire format: tag, then a
// length-delimited sub-message per field.
func decodeTimestamps(b []byte) (created, finished time.Time) {
	i := 0
	for i < len(b) {
		tag, n := readVarint(b[i:])
		if n == 0 {
			return
		}
		i += n
		field := tag >> 3
		wt := tag & 7
		switch wt {
		case 2: // length-delimited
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
		field := tag >> 3
		wt := tag & 7
		if wt == 0 {
			v, m := readVarint(b[i:])
			i += m
			switch field {
			case 1:
				secs = int64(v)
			case 2:
				nanos = int64(v)
			}
		} else {
			break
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
