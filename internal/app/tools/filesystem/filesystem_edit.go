package filesystem

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"github.com/justwasm/pigasus/internal/app/tools"
)

// ArtifactMetadata is the artifact half of a write's arguments — the subset
// of codeium_common_pb.ArtifactMetadata a file-creation call carries.
//
// 【一手】 tools_pb.(*FileEdit).GetArtifactMetadata (recovered symbol
// 0x6b59220 in the 1.3.4 extract, 0x1008baea0 in 1.5.17) proves the
// reference's write payload carries this message; artifacts.tmpl and
// generative_ui/SKILL.md name UserFacing and RequestFeedback as the keys
// the model sets. A nil pointer means the model did not send the key, which
// is different from sending false.
type ArtifactMetadata struct {
	Summary         string `json:"summary"`
	UserFacing      *bool  `json:"userFacing"`
	RequestFeedback *bool  `json:"requestFeedback"`
}

// ArtifactWriteHook, when set, records the artifact sidecar for a path that
// landed in the conversation's artifact directory. It is a hook rather than
// a direct import so internal/app/tools stays free of internal/app/artifacts
// (the same seam TriggeredMemoriesHook uses).
var ArtifactWriteHook func(path string, meta ArtifactMetadata)

// recordArtifact hands a completed write to the host's artifact layer.
func recordArtifact(path string, meta ArtifactMetadata) {
	if ArtifactWriteHook != nil {
		ArtifactWriteHook(path, meta)
	}
}

// createFileSchema is the write declaration. artifactMetadata is optional:
// the reference's write tool accepts it on any write and only the artifact
// directory acts on it, so the schema must not require it.
var createFileSchema = json.RawMessage(`{"type":"object","properties":{` +
	`"path":{"type":"string"},` +
	`"content":{"type":"string"},` +
	`"overwrite":{"type":"boolean"},` +
	`"artifactMetadata":{"type":"object","properties":{` +
	`"summary":{"type":"string","description":"One-line summary of the artifact."},` +
	`"userFacing":{"type":"boolean","description":"Whether the artifact is shown to the user in the conversation and listed in the artifact panel."},` +
	`"requestFeedback":{"type":"boolean","description":"Whether the artifact asks the user for review."}` +
	`}}` +
	`},"required":["path","content"]}`)

// CreateFile — Source: tools.create_file (v4 32 #14). The new primary
// file-write tool. Renamed from 1.3.3 write_file to match v4 naming.
type CreateFile struct{ Workspace string }

func (c *CreateFile) Name() string { return "create_file" }
func (c *CreateFile) Schema() json.RawMessage {
	return createFileSchema
}
func (c *CreateFile) Run(ctx context.Context, args json.RawMessage) (any, error) {
	start := time.Now()
	var p struct {
		Path             string           `json:"path"`
		Content          string           `json:"content"`
		Overwrite        bool             `json:"overwrite"`
		ArtifactMetadata ArtifactMetadata `json:"artifact_metadata"`
	}
	if err := tools.ArgsOf(args, &p); err != nil {
		return nil, err
	}
	full, err := tools.WorkspacePath(c.Workspace, p.Path)
	if err != nil {
		return nil, err
	}
	if _, statErr := os.Stat(full); statErr == nil && !p.Overwrite {
		return tools.ResultStamp(start) + fmt.Sprintf("Encountered error in tool execution: %s already exists. To overwrite it, retry with Overwrite=true. To edit it, view its contents first and use a code edit tool. Otherwise, choose a different file name", full), nil
	}
	if err := os.MkdirAll(filepath.Dir(full), 0755); err != nil {
		return nil, err
	}
	if err := os.WriteFile(full, []byte(p.Content), 0644); err != nil {
		return nil, err
	}
	recordArtifact(full, p.ArtifactMetadata)
	res := tools.ResultStamp(start) + "Created file."
	if TriggeredMemoriesHook != nil {
		if mem := TriggeredMemoriesHook(c.Workspace, full); mem != "" {
			res += mem
		}
	}
	return res, nil
}

// WriteFile — Alias of CreateFile. The original 1.3.3 name for the file-
// write tool, preserved as an alias struct so that 1.3.3 callers that
// still invoke "write_file" keep working after the v4 rename.
type WriteFile struct{ Workspace string }

func (w *WriteFile) Name() string { return "write_file" }
func (w *WriteFile) Schema() json.RawMessage {
	return createFileSchema
}
func (w *WriteFile) Run(ctx context.Context, args json.RawMessage) (any, error) {
	var p struct {
		Append bool `json:"append"`
	}
	if err := tools.ArgsOf(args, &p); err != nil {
		return nil, err
	}
	if p.Append {
		start := time.Now()
		if _, err := (&AppendFile{Workspace: w.Workspace}).Run(ctx, args); err != nil {
			return nil, err
		}
		return tools.ResultStamp(start) + "Created file.", nil
	}
	return (&CreateFile{Workspace: w.Workspace}).Run(ctx, args)
}

// EditFile — Source: tools.edit_file. Applies a search/replace edit, or several
// of them atomically.
//
// 【一手】 the 1.5.23 request body advertises both forms and states the contract
// on the wire itself:
//
//  1. For one change, set Target and Replacement. To change several separate
//     places in the same file, set Edits to a list of {Target, Replacement}
//     pairs instead and make them all in one call.
//  4. Every Target in Edits is located in the file as it is before the call, so
//     edits must not overlap or build on each other; to change neighboring
//     text, put it in one edit. If any edit fails, no edits are applied and
//     every failing edit is reported.
//
// The old single-edit path stays byte-identical in behaviour (its result text is
// pinned by result_text_test.go); the Edits path is new here and follows the
// wire description literally, including the all-or-nothing write.
type EditFile struct{ Workspace string }

func (e *EditFile) Name() string { return "edit_file" }
func (e *EditFile) Schema() json.RawMessage {
	return json.RawMessage(`{"type":"object","properties":{"path":{"type":"string"},` +
		`"oldString":{"type":"string"},"newString":{"type":"string"},` +
		`"target":{"type":"string"},"replacement":{"type":"string"},` +
		`"edits":{"type":"array","items":{"type":"object","properties":{` +
		`"target":{"type":"string"},"replacement":{"type":"string"}},` +
		`"required":["target","replacement"]}},` +
		`"artifactMetadata":{"type":"object","properties":{"summary":{"type":"string"},` +
		`"userFacing":{"type":"boolean"},"requestFeedback":{"type":"boolean"}}}}` +
		`,"required":["path"]}`)
}

// editPair is one {Target, Replacement} entry of the Edits form.
type editPair struct {
	Target      string `json:"target"`
	Replacement string `json:"replacement"`
}

// applyEdits applies every pair to content "as it is before the call" and writes
// the file only if all of them matched.
//
// The ordering rule from the wire description is what decides the algorithm:
// edits must not build on each other, so each Target is located against the
// ORIGINAL text and the replacements are spliced back by position. Applying them
// one after another would let edit 2 match text that edit 1 created, which the
// contract forbids — and would silently succeed on input the reference rejects.
func applyEdits(content string, pairs []editPair, full string, start time.Time) (result string, changed bool, err error) {
	type span struct {
		start, end          int
		replacement, target string
	}
	var spans []span
	var failures []string
	for i, pair := range pairs {
		if pair.Target == "" {
			failures = append(failures, fmt.Sprintf("edit %d: Target is required", i))
			continue
		}
		// Rule 3: "If a Target appears multiple times in the file, every
		// occurrence is replaced." One pair can therefore cover several spans;
		// collect them all rather than only the first match.
		from, found := 0, false
		for {
			idx := strings.Index(content[from:], pair.Target)
			if idx < 0 {
				break
			}
			at := from + idx
			spans = append(spans, span{start: at, end: at + len(pair.Target), replacement: pair.Replacement, target: pair.Target})
			found = true
			from = at + len(pair.Target)
		}
		if !found {
			failures = append(failures, fmt.Sprintf("edit %d: target content not found in the file; the Target must exactly match existing file text, including whitespace", i))
		}
	}
	if len(failures) > 0 {
		// Nothing is written: "If any edit fails, no edits are applied and every
		// failing edit is reported."
		return tools.ResultStamp(start) + "Encountered error in tool execution: " + strings.Join(failures, "; "), false, nil
	}
	// Overlap detection against the original coordinates. Two edits overlap when
	// one Target's matched range starts before the other's ends and after its
	// start. sorting by start makes this a single pass.
	sorted := append([]span(nil), spans...)
	sort.Slice(sorted, func(i, j int) bool { return sorted[i].start < sorted[j].start })
	for i := 1; i < len(sorted); i++ {
		if sorted[i].start < sorted[i-1].end {
			return tools.ResultStamp(start) + fmt.Sprintf("Encountered error in tool execution: edits %q and %q overlap; put neighboring changes in one edit",
				sorted[i-1].target, sorted[i].target), false, nil
		}
	}

	var b strings.Builder
	prev := 0
	for _, s := range sorted {
		b.WriteString(content[prev:s.start])
		b.WriteString(s.replacement)
		prev = s.end
	}
	b.WriteString(content[prev:])
	updated := b.String()

	if err := os.WriteFile(full, []byte(updated), 0644); err != nil {
		return "", false, err
	}

	firstLine := strings.Count(content[:sorted[0].start], "\n") + 1
	added, removed := 0, 0
	for _, s := range sorted {
		added += countTextLines(s.replacement)
		removed += countTextLines(s.target)
	}
	return tools.ResultStamp(start) + fmt.Sprintf("Made %d replacements in %s starting at line %d (+%d/-%d lines).",
		len(sorted), full, firstLine, added, removed), true, nil
}

func executeEdit(content, oldStr, newStr, full string, start time.Time) (string, error) {
	if !strings.Contains(content, oldStr) {
		return tools.ResultStamp(start) + "Encountered error in tool execution: target content not found in the file; the Target must exactly match existing file text, including whitespace", nil
	}
	line := strings.Count(content[:strings.Index(content, oldStr)], "\n") + 1
	updated := strings.Replace(content, oldStr, newStr, 1)
	if err := os.WriteFile(full, []byte(updated), 0644); err != nil {
		return "", err
	}
	return tools.ResultStamp(start) + fmt.Sprintf("Made 1 replacement in %s starting at line %d (+%d/-%d lines).",
		full, line, countTextLines(newStr), countTextLines(oldStr)), nil
}

func (e *EditFile) Run(ctx context.Context, args json.RawMessage) (any, error) {
	start := time.Now()
	var p struct {
		Path             string           `json:"path"`
		OldString        string           `json:"oldString"`
		NewString        string           `json:"newString"`
		Target           string           `json:"target"`
		Replacement      string           `json:"replacement"`
		Edits            []editPair       `json:"edits"`
		ArtifactMetadata ArtifactMetadata `json:"artifact_metadata"`
	}
	if err := tools.ArgsOf(args, &p); err != nil {
		return nil, err
	}
	if p.OldString == "" {
		p.OldString = p.Target
	}
	if p.NewString == "" {
		p.NewString = p.Replacement
	}
	full, err := tools.WorkspacePath(e.Workspace, p.Path)
	if err != nil {
		return nil, err
	}
	data, err := os.ReadFile(full)
	if err != nil {
		return nil, err
	}

	// The atomic multi-edit form. It is mutually exclusive with the single-edit
	// fields: the wire description says "instead of Target and Replacement", so a
	// call that sets both is a caller error rather than an order to merge them.
	if len(p.Edits) > 0 {
		if p.OldString != "" {
			return nil, fmt.Errorf("edit_file: set either Edits or Target/Replacement, not both")
		}
		res, changed, err := applyEdits(string(data), p.Edits, full, start)
		if err != nil {
			return nil, err
		}
		if changed {
			recordArtifact(full, p.ArtifactMetadata)
			if TriggeredMemoriesHook != nil {
				res += TriggeredMemoriesHook(e.Workspace, full)
			}
		}
		return res, nil
	}

	if p.OldString == "" {
		return nil, fmt.Errorf("edit_file: Target is required")
	}
	res, err := executeEdit(string(data), p.OldString, p.NewString, full, start)
	if err != nil {
		return nil, err
	}
	// An edit to an artifact refreshes its sidecar's updatedAt; the
	// reference's FileEdit carries artifactMetadata for exactly this case.
	// A failed edit (target text not found) returns a result, not an error,
	// so the success check is the result text — same guard as the memory
	// hook below.
	if !strings.Contains(res, "Encountered error in tool execution") {
		recordArtifact(full, p.ArtifactMetadata)
	}
	if TriggeredMemoriesHook != nil && !strings.Contains(res, "Encountered error in tool execution") {
		if mem := TriggeredMemoriesHook(e.Workspace, full); mem != "" {
			res += mem
		}
	}
	return res, nil
}

func countTextLines(s string) int {
	if s == "" {
		return 0
	}
	s = strings.TrimSuffix(s, "\n")
	return strings.Count(s, "\n") + 1
}

// AppendFile — Source: tools.append_file. Backward-compat (not in v4 32
// list, but kept for 1.3.3 callers).
type AppendFile struct{ Workspace string }

func (a *AppendFile) Name() string { return "append_file" }
func (a *AppendFile) Schema() json.RawMessage {
	return createFileSchema
}
func (a *AppendFile) Run(ctx context.Context, args json.RawMessage) (any, error) {
	var p struct {
		Path             string           `json:"path"`
		Content          string           `json:"content"`
		ArtifactMetadata ArtifactMetadata `json:"artifact_metadata"`
	}
	if err := tools.ArgsOf(args, &p); err != nil {
		return nil, err
	}
	full, err := tools.WorkspacePath(a.Workspace, p.Path)
	if err != nil {
		return nil, err
	}
	if err := os.MkdirAll(filepath.Dir(full), 0755); err != nil {
		return nil, err
	}
	content := p.Content
	// AGY 1.5.10: File append tool now preserves CRLF line endings when appending to a CRLF file.
	if existing, err := os.ReadFile(full); err == nil && bytes.Contains(existing, []byte("\r\n")) {
		content = strings.ReplaceAll(strings.ReplaceAll(content, "\r\n", "\n"), "\n", "\r\n")
	}
	f, err := os.OpenFile(full, os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0644)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	if _, err = f.WriteString(content); err != nil {
		return nil, err
	}
	recordArtifact(full, p.ArtifactMetadata)
	return nil, nil
}
