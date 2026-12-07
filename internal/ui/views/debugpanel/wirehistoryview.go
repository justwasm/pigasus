package debugpanel

import (
	"fmt"
	"strconv"
	"strings"
	"time"

	"github.com/charmbracelet/x/ansi"

	"github.com/justwasm/pigasus/internal/core/wirehistory"
	"github.com/justwasm/pigasus/palette"
)

const wireHistoryCacheNote = "Prefix comparison is a cache heuristic, not a confirmed provider cache hit."

// WireHistoryState is the current conversation's retained model-call history.
type WireHistoryState struct {
	Calls []wirehistory.Call
	// ToolCalls is the store's cumulative count of tool-enabled model calls,
	// not a count of user turns. One user turn can make several model calls.
	ToolCalls int
	Available bool
	Width     int
}

// WireHistoryHeaderLines distinguishes retained calls from user turns and HTTP traffic.
func WireHistoryHeaderLines(st WireHistoryState) []string {
	count := "history unavailable"
	if st.Available {
		count = countLabel(len(st.Calls), "retained call") + "  ·  " + countLabel(st.ToolCalls, "tool-enabled call") + " total"
	}
	head := "\x1b[1m" + palette.SubtleOpen + "└ Wire history\x1b[0m" + palette.DimGrayOpen + "  ·  " + count + palette.DimGrayClose
	notes := []string{
		"Call counts are not user turns; no-tools does not imply compaction.",
		wireHistoryCacheNote,
		"Host-observed fields, not raw HTTP. Retained bodies may be truncated; Requests shows HTTP captures.",
	}
	if len(st.Calls) == 0 {
		notes[0] = "No retained model calls for this conversation yet."
	}
	lines := []string{head}
	for _, note := range notes {
		lines = append(lines, "   "+palette.DimGrayOpen+note+palette.DimGrayClose)
	}
	return lines
}

// WireHistoryRows builds a chronological outline, with one fold per model call.
func WireHistoryRows(st WireHistoryState) []FoldRow {
	rows := make([]FoldRow, 0, len(st.Calls))
	for i, call := range st.Calls {
		children := make([]FoldRow, 0, len(call.Messages)+3)
		if i > 0 {
			children = append(children, FoldRow{
				ID:     wireHistoryID(call.Index, "compare"),
				Text:   wireHistoryComparison(st.Calls[i-1], call),
				Detail: []string{wireHistoryCacheNote},
			})
		}
		for _, field := range wireHistoryFields(call) {
			text := fmt.Sprintf("%s · %s", field.label, HumanBytes(field.message.Bytes))
			if field.message.Truncated {
				text += " · body truncated"
			}
			row := FoldRow{ID: wireHistoryID(call.Index, field.part), Text: text}
			if field.message.Text != "" {
				row.Detail = []string{wireHistoryPreview(field.message.Text, st.Width)}
			}
			children = append(children, row)
		}
		text := wireHistoryCallTitle(call)
		if call.Truncated {
			text += " · message list truncated"
		}
		rows = append(rows, FoldRow{
			ID:       wireHistoryID(call.Index, "call"),
			Text:     "\x1b[1m" + palette.SubtleOpen + text + "\x1b[0m",
			Children: children,
		})
	}
	return rows
}

// wireHistoryField names one retained prologue or message body.
type wireHistoryField struct {
	part, label string
	message     wirehistory.Message
}

// wireHistoryFields gives the outline and reader the same wire order and labels.
func wireHistoryFields(call wirehistory.Call) []wireHistoryField {
	fields := make([]wireHistoryField, 0, len(call.Messages)+2)
	fields = append(fields,
		wireHistoryField{part: "sys", label: "system", message: call.System},
		wireHistoryField{part: "tools", label: "tools", message: call.Tools},
	)
	for i, message := range call.Messages {
		role := message.Role
		if role == "" {
			role = "message"
		}
		fields = append(fields, wireHistoryField{
			part:    strconv.Itoa(i),
			label:   fmt.Sprintf("#%d %s", i+1, role),
			message: message,
		})
	}
	return fields
}

// wireHistoryID keeps row identity independent of fold state and retention-window offsets.
func wireHistoryID(index int, part string) string {
	return fmt.Sprintf("w-%d-%s", index, part)
}

// wireHistoryCallTitle labels a call by its absolute sequence, not by a user-turn number.
func wireHistoryCallTitle(call wirehistory.Call) string {
	kind := call.Kind
	if kind == "" {
		kind = "unknown kind"
	}
	return fmt.Sprintf("Call #%d · %s · %s · %s", call.Index+1, kind, call.Model, countLabel(len(call.Messages), "message"))
}

// wireHistoryPreview clips by terminal cells without splitting UTF-8 or grapheme clusters.
func wireHistoryPreview(text string, width int) string {
	if width <= 0 {
		width = 100
	}
	text = strings.TrimSpace(frameRowWhitespace.Replace(ansi.Strip(text)))
	return ansi.Truncate(text, max(1, width-7), "…")
}

// wireHistoryComparison summarizes the first observed difference, without promising cache reuse.
func wireHistoryComparison(prev, next wirehistory.Call) string {
	prefix := fmt.Sprintf("vs Call #%d · ", prev.Index+1)
	if prev.Truncated || next.Truncated {
		return prefix + "comparison incomplete: retained message list truncated"
	}
	d := wirehistory.Compare(prev, next)
	if prev.Model != next.Model {
		return prefix + "model changed; cache reuse unknown"
	}
	changes := []struct {
		changed bool
		name    string
	}{
		{d.SystemChanged, "system changed"},
		{d.ToolsChanged, "tools changed"},
	}
	var facts []string
	for _, change := range changes {
		if change.changed {
			facts = append(facts, change.name)
		}
	}
	switch {
	case d.FirstDivergentMessage >= 0:
		facts = append(facts, fmt.Sprintf("first changed message #%d", d.FirstDivergentMessage+1))
	case d.AddedMessages < 0:
		facts = append(facts, fmt.Sprintf("message list shortened by %d", -d.AddedMessages))
	case d.AddedMessages > 0:
		facts = append(facts, fmt.Sprintf("append-only +%d messages", d.AddedMessages))
	default:
		facts = append(facts, "messages unchanged")
	}
	facts = append(facts, fmt.Sprintf("candidate prefix: %s", countLabel(wirehistory.ReusablePrefix(d), "message")))
	return prefix + strings.Join(facts, " · ")
}

// WireHistoryBody opens retained text, never the outline's shortened preview.
func WireHistoryBody(id string, st WireHistoryState) Body {
	for i, call := range st.Calls {
		base := wireHistoryID(call.Index, "")
		if !strings.HasPrefix(id, base) {
			continue
		}
		body := Body{Title: wireHistoryCallTitle(call)}
		if call.Truncated {
			body.Note = "Retained message list truncated; omitted messages unavailable."
		}
		part := strings.TrimPrefix(id, base)
		switch part {
		case "call", "compare":
			body.Parts = []ReaderPart{{Label: "call", Text: wireHistoryCallFacts(call)}}
			if i > 0 {
				body.Parts = append(body.Parts, ReaderPart{Label: "comparison", Text: wireHistoryComparison(st.Calls[i-1], call) + "\n" + wireHistoryCacheNote})
			} else {
				body.Parts = append(body.Parts, ReaderPart{Label: "comparison", Text: "No previous retained call to compare.\n" + wireHistoryCacheNote})
			}
			if part == "compare" {
				return body
			}
		}
		truncatedBody := false
		for _, field := range wireHistoryFields(call) {
			if part != "call" && part != field.part {
				continue
			}
			label := field.label
			if field.message.Truncated {
				label += " · body truncated"
				truncatedBody = true
			}
			body.Parts = append(body.Parts, ReaderPart{Label: label, Text: field.message.Text})
		}
		if truncatedBody {
			body.Note = strings.TrimSpace(body.Note + " Retained body truncated; unavailable tails cannot be read or copied.")
		}
		if len(body.Parts) > 0 {
			return body
		}
	}
	return Body{Title: id, Parts: []ReaderPart{{Text: "This model call is no longer in the retained history."}}}
}

// wireHistoryCallFacts keeps model-call metadata distinct from provider usage and user turns.
func wireHistoryCallFacts(call wirehistory.Call) string {
	facts := wireHistoryCallTitle(call)
	if !call.At.IsZero() {
		facts += "\nObserved at: " + call.At.Format(time.RFC3339)
	}
	return facts + "\nHost-observed fields, not a raw HTTP payload. Call count is not a user-turn count.\nNo-tools does not imply compaction."
}

// syncWireHistory reads live history so background model calls appear without a keypress.
func (p *Panel) syncWireHistory() {
	st := WireHistoryState{Width: p.width()}
	if p.seams.WireHistory != nil {
		st.Calls, st.ToolCalls, st.Available = p.seams.WireHistory()
	}
	p.historyState = st
	p.wireHistory.reset(WireHistoryRows(st))
}

// wireHistoryFrame draws a separate outline in the inspector's shared frame.
func (p *Panel) wireHistoryFrame() []string {
	p.syncWireHistory()
	heading := WireHistoryHeaderLines(p.historyState)
	height := p.height()
	if height <= 0 {
		height = 24
	}
	heading = heading[:min(len(heading), max(1, height-frameChrome-1))]
	p.historyHeadingRows = len(heading)
	return p.foldFrame(&p.wireHistory, heading, "enter fold  ·  v read retained body  ·  esc close  ·  ↑/↓ select  ·  o/p open/close all  ·  y copy row")
}
