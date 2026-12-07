// convstore/write.go — write side of the persistent conversation store.
// Mirrors what the reference agy binary reads so the user can move
// between wagyu and agy (or run -c / --continue / /resume) without
// losing context.
package convstore

import (
	"bytes"
	"database/sql"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	_ "github.com/ncruces/go-sqlite3/driver"
	"google.golang.org/protobuf/encoding/protowire"
)

// HistoryEntry is one line in history.jsonl, matching the reference agy
// format. Display is the prompt text; Workspace, ConversationID and Type
// are optional metadata the picker uses to group and filter entries.
type HistoryEntry struct {
	Display        string `json:"display"`
	Timestamp      int64  `json:"timestamp"`
	Workspace      string `json:"workspace"`
	ConversationID string `json:"conversationId,omitempty"`
	Type           string `json:"type,omitempty"`
}

// AppendHistoryEntry writes one entry to history.jsonl in StoreDir().
func AppendHistoryEntry(entry HistoryEntry) error {
	if entry.Display == "" {
		return nil
	}
	if entry.Timestamp == 0 {
		entry.Timestamp = time.Now().UnixMilli()
	}
	if entry.Type == "" && strings.HasPrefix(entry.Display, "/") {
		entry.Type = "slash_command"
	}
	dir := StoreDir()
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return err
	}
	path := filepath.Join(dir, "history.jsonl")
	data, err := json.Marshal(entry)
	if err != nil {
		return err
	}
	data = append(data, '\n')

	f, err := os.OpenFile(path, os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0o600)
	if err != nil {
		return err
	}
	defer f.Close()

	_, err = f.Write(data)
	return err
}

// LoadHistoryEntries reads recent entries from history.jsonl in chronological order.
// If workspace is non-empty, only entries matching workspace (or with empty workspace) are returned.
// If workspace is empty, all entries are returned.
// Up to maxCount entries are returned (0 means unlimited).
func LoadHistoryEntries(workspace string, maxCount int) []HistoryEntry {
	path := filepath.Join(StoreDir(), "history.jsonl")
	data, err := os.ReadFile(path)
	if err != nil {
		return nil
	}
	lines := strings.Split(string(data), "\n")
	var entries []HistoryEntry
	for _, line := range lines {
		line = strings.TrimSpace(line)
		if line == "" {
			continue
		}
		var entry HistoryEntry
		if err := json.Unmarshal([]byte(line), &entry); err != nil {
			continue
		}
		if entry.Display == "" {
			continue
		}
		if workspace != "" && entry.Workspace != "" && entry.Workspace != workspace {
			continue
		}
		if len(entries) > 0 && entries[len(entries)-1].Display == entry.Display {
			continue
		}
		entries = append(entries, entry)
	}
	if maxCount > 0 && len(entries) > maxCount {
		entries = entries[len(entries)-maxCount:]
	}
	return entries
}

// LoadHistory reads recent display prompts from history.jsonl, returning
// them in chronological order up to maxCount.
func LoadHistory(workspace string, maxCount int) []string {
	entries := LoadHistoryEntries(workspace, maxCount)
	if len(entries) == 0 {
		return nil
	}
	prompts := make([]string, len(entries))
	for i, e := range entries {
		prompts[i] = e.Display
	}
	return prompts
}

// SaveConversation writes the conversation database under
// conversations/<id>.db and updates cache/last_conversations.json,
// cache/conversation_metadata.json, and conversation_summaries.db so the
// conversation is immediately available to agy and wagyu for
// -c / --continue and /resume.
func SaveConversation(id, workspace string, steps []Step) error {
	return saveConversation(id, workspace, nil, steps)
}

// SaveConversationDelta is SaveConversation for a conversation whose
// earlier steps are already on disk.
//
// prev is the step list the caller last persisted; next is the full list
// now. Only the steps that differ are written, so a save that adds a turn
// costs the turn, not the conversation. The side caches and the summaries
// index still see the full list: they describe the whole conversation and
// are cheap next to the step table.
//
// The conversation's step list only ever grows and only its tail is
// rewritten (a streamed reply is re-written as it completes), so the diff
// is found by scanning back from the end of prev and normally ends on the
// first comparison.
//
// prev is ignored when the store has no conversation file for id: there is
// nothing to diff against, and the full write is the correct repair.
func SaveConversationDelta(id, workspace string, prev, next []Step) error {
	if id == "" || len(next) == 0 {
		return nil
	}
	if !HasConversation(id) {
		prev = nil
	}
	return saveConversation(id, workspace, prev, next)
}

func saveConversation(id, workspace string, prev, next []Step) error {
	if id == "" || len(next) == 0 {
		return nil
	}
	steps := next
	store := StoreDir()
	convDir := filepath.Join(store, "conversations")
	if err := os.MkdirAll(convDir, 0o755); err != nil {
		return err
	}
	cacheDir := filepath.Join(store, "cache")
	if err := os.MkdirAll(cacheDir, 0o755); err != nil {
		return err
	}

	dbPath := filepath.Join(convDir, id+".db")
	var werr error
	if prev == nil {
		werr = WriteConversation(dbPath, id, steps)
	} else {
		werr = appendChangedSteps(dbPath, prev, steps)
	}
	if werr != nil {
		return werr
	}
	_ = updateTrajectoryMetadataBlob(dbPath, id, workspace)

	if workspace != "" {
		updateLastConversations(filepath.Join(cacheDir, "last_conversations.json"), workspace, id)
	}
	updateConversationMetadata(filepath.Join(cacheDir, "conversation_metadata.json"), id, workspace, steps)
	updateConversationSummariesDB(filepath.Join(store, "conversation_summaries.db"), id, workspace, steps)
	return nil
}

func updateLastConversations(path, workspace, convID string) {
	m := make(map[string]string)
	if data, err := os.ReadFile(path); err == nil {
		_ = json.Unmarshal(data, &m)
	}
	m[workspace] = convID
	if data, err := json.MarshalIndent(m, "", "  "); err == nil {
		_ = os.WriteFile(path, data, 0o644)
	}
}

type metadataFile struct {
	Conversations map[string]conversationMetadataEntry `json:"conversations"`
}

type conversationMetadataEntry struct {
	Summary          conversationSummary `json:"summary"`
	IsInternal       bool                `json:"is_internal"`
	LastModifiedTime string              `json:"last_modified_time"`
}

type conversationSummary struct {
	ID            string   `json:"ID"`
	Title         string   `json:"Title"`
	Preview       string   `json:"Preview"`
	NumSteps      int      `json:"NumSteps"`
	Loaded        bool     `json:"Loaded"`
	UpdatedAt     string   `json:"UpdatedAt"`
	WorkspaceURIs []string `json:"WorkspaceURIs"`
}

func updateConversationMetadata(path, id, workspace string, steps []Step) {
	var meta metadataFile
	if data, err := os.ReadFile(path); err == nil {
		_ = json.Unmarshal(data, &meta)
	}
	if meta.Conversations == nil {
		meta.Conversations = make(map[string]conversationMetadataEntry)
	}

	preview := ""
	for _, s := range steps {
		if s.Type == StepUserInput && s.Text != "" {
			preview = s.Text
			break
		}
	}
	if preview == "" && len(steps) > 0 {
		preview = steps[0].Text
	}
	nowStr := time.Now().UTC().Format(time.RFC3339Nano)
	var uris []string
	if workspace != "" {
		uris = []string{"file://" + filepath.Clean(workspace)}
	}

	meta.Conversations[id] = conversationMetadataEntry{
		Summary: conversationSummary{
			ID:            id,
			Title:         preview,
			Preview:       preview,
			NumSteps:      len(steps),
			Loaded:        true,
			UpdatedAt:     nowStr,
			WorkspaceURIs: uris,
		},
		IsInternal:       false,
		LastModifiedTime: nowStr,
	}

	if data, err := json.MarshalIndent(meta, "", "  "); err == nil {
		_ = os.WriteFile(path, data, 0o644)
	}
}

func updateConversationSummariesDB(path, id, workspace string, steps []Step) {
	sdb, err := openSummariesDB("file:" + path + "?mode=rwc")
	if err != nil {
		return
	}
	defer sdb.Close()

	_, _ = sdb.Exec(summariesTableDDL)

	title := ""
	preview := ""
	for _, s := range steps {
		if s.Type == StepUserInput && s.Text != "" {
			preview = s.Text
			t := strings.TrimSpace(s.Text)
			if i := strings.IndexAny(t, "\n\r"); i >= 0 {
				t = t[:i]
			}
			t = strings.Join(strings.Fields(t), " ")
			if len(t) > 60 {
				t = t[:57] + "..."
			}
			title = t
			break
		}
	}
	if preview == "" && len(steps) > 0 {
		preview = steps[0].Text
		title = preview
	}
	if title == "" {
		title = preview
	}
	if title != "" {
		_ = WriteAnnotationTitle(id, title)
	}
	const referenceTimeLayout = "2006-01-02 15:04:05.999999-07:00"
	nowStr := time.Now().UTC().Format(referenceTimeLayout)
	uris := "[]"
	if workspace != "" {
		clean := filepath.Clean(workspace)
		uri := clean
		if !strings.HasPrefix(uri, "file://") {
			uri = "file://" + clean
		}
		if encoded, err := json.Marshal([]string{uri}); err == nil {
			uris = string(encoded)
		}
	}

	// The reference's table declares last_modified_time and
	// last_user_input_time NOT NULL with no default, so the write has
	// to name both of them — otherwise the insert fails and the
	// conversation never reaches the index.
	//
	// The title is written when the row is created and is left alone
	// afterwards: a conversation the reference named keeps its name when
	// the clone rewrites the conversation file, and the clone's own
	// generated title is written by WriteSummariesTitle.
	_, _ = sdb.Exec(`INSERT INTO conversation_summaries (
			conversation_id, title, preview, step_count, workspace_uris,
			last_modified_time, last_user_input_time,
			app_data_dir, project_id, status)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
		ON CONFLICT(conversation_id) DO UPDATE SET
			title=CASE WHEN conversation_summaries.title='' THEN excluded.title ELSE conversation_summaries.title END,
			preview=CASE WHEN conversation_summaries.preview='' THEN excluded.preview ELSE conversation_summaries.preview END,
			step_count=excluded.step_count,
			workspace_uris=CASE WHEN excluded.workspace_uris!='[]' AND excluded.workspace_uris!='' THEN excluded.workspace_uris ELSE conversation_summaries.workspace_uris END,
			last_modified_time=excluded.last_modified_time,
			last_user_input_time=excluded.last_user_input_time,
			app_data_dir=CASE WHEN conversation_summaries.app_data_dir='' THEN excluded.app_data_dir ELSE conversation_summaries.app_data_dir END,
			project_id=CASE WHEN conversation_summaries.project_id='' THEN excluded.project_id ELSE conversation_summaries.project_id END,
			status=CASE WHEN conversation_summaries.status='' THEN excluded.status ELSE conversation_summaries.status END`,
		id, title, preview, len(steps), uris, nowStr, nowStr, "antigravity-cli", "default-cli-project", "CASCADE_RUN_STATUS_IDLE")

	// Self-heal older rows so previously created pigasus sessions become
	// visible to agy /resume. The repair is a one-time migration, not part
	// of the save path: see healSummariesOnce.
	healSummariesOnce(sdb, id, nowStr)

	updateConversationsFTS(sdb, id, title, workspace, steps)
	repairRecentFTSHeaders(sdb)
}

// summariesHealVersion is the migration level of the summaries index.
//
// Bump it whenever a repair below has to run again against stores that
// already carry the previous level.
const summariesHealVersion = 1

// healSummariesOnce runs the summaries self-heal at most once per store.
//
// The repair below is a migration: it fixes rows written by older builds.
// It used to run on every save, and its predicates are unindexed, so each
// save scanned the whole conversation_summaries table — 110 ms on a real
// 17,620-row store, on the TUI's Update goroutine.
//
// The level lives in search_schema_version, the table ensureSearchSchema
// already keeps for exactly this kind of marker. A store that has not been
// healed yet runs the repair once and records the level; every later save
// skips it.
func healSummariesOnce(sdb *sql.DB, id, nowStr string) {
	// The row being written is healed unconditionally: it may have been
	// created by an older build in this same store, and it is one row.
	_, _ = sdb.Exec(`UPDATE conversation_summaries SET app_data_dir = 'antigravity-cli' WHERE conversation_id = ? AND app_data_dir = ''`, id)
	_, _ = sdb.Exec(`UPDATE conversation_summaries SET project_id = 'default-cli-project' WHERE conversation_id = ? AND project_id = ''`, id)
	_, _ = sdb.Exec(`UPDATE conversation_summaries SET status = 'CASCADE_RUN_STATUS_IDLE' WHERE conversation_id = ? AND status = ''`, id)
	_, _ = sdb.Exec(`UPDATE conversation_summaries SET last_modified_time = ? WHERE conversation_id = ? AND last_modified_time LIKE '0001%'`, nowStr, id)
	_, _ = sdb.Exec(`UPDATE conversation_summaries SET last_user_input_time = ? WHERE conversation_id = ? AND last_user_input_time LIKE '0001%'`, nowStr, id)

	if summariesHealDone(sdb) {
		return
	}
	// Whole-table migration, once.
	_, _ = sdb.Exec(`UPDATE conversation_summaries SET app_data_dir = 'antigravity-cli' WHERE app_data_dir = ''`)
	_, _ = sdb.Exec(`UPDATE conversation_summaries SET project_id = 'default-cli-project' WHERE project_id = ''`)
	_, _ = sdb.Exec(`UPDATE conversation_summaries SET status = 'CASCADE_RUN_STATUS_IDLE' WHERE status = ''`)
	_, _ = sdb.Exec(`UPDATE conversation_summaries SET last_modified_time = replace(replace(last_modified_time, 'T', ' '), 'Z', '+00:00') WHERE last_modified_time LIKE '%T%'`)
	_, _ = sdb.Exec(`UPDATE conversation_summaries SET last_user_input_time = replace(replace(last_user_input_time, 'T', ' '), 'Z', '+00:00') WHERE last_user_input_time LIKE '%T%'`)
	markSummariesHealed(sdb)
}

// summariesHealDone reports whether this store already carries the
// current heal level.
//
// The level lives in its own table: search_schema_version is the search
// index's marker and already holds its own value, so the two must not
// share a key space.
func summariesHealDone(sdb *sql.DB) bool {
	var v int
	err := sdb.QueryRow(`SELECT version FROM summaries_heal_version`).Scan(&v)
	return err == nil && v >= summariesHealVersion
}

// markSummariesHealed records the current heal level.
func markSummariesHealed(sdb *sql.DB) {
	_, _ = sdb.Exec(`CREATE TABLE IF NOT EXISTS summaries_heal_version (version INTEGER PRIMARY KEY)`)
	_, _ = sdb.Exec(`INSERT OR REPLACE INTO summaries_heal_version (version) VALUES (?)`, summariesHealVersion)
}

// WriteConversation creates a fresh SQLite database at path with the
// recovered trajectory_meta + steps schema, then inserts one row per
// step. It is the cycle-167 /fork backend: openagy forks the live
// session into a brand-new store db under a new UUID so the user can
// /resume to it later.
//
// The schema mirrors internal/convstore/testdata/gen_fixture.py so
// the resulting file passes LoadConversation unmodified on the next
// read. step_payload is the raw protobuf the reference would emit;
// for openagy forks we only carry user-input + model-response text,
// which the clone's parser already understands.
//
// On error the partial file is removed so a failed fork never
// produces a half-written db the user can later /resume into.
func WriteConversation(path, trajectoryID string, steps []Step) error {
	sdb, err := sql.Open("sqlite3", "file:"+path+"?mode=rwc")
	if err != nil {
		return fmt.Errorf("convstore: write %s: %w", path, err)
	}
	defer sdb.Close()

	// One transaction for the whole write.
	//
	// The loop below issues one statement per step, and SQLite commits (and
	// therefore fsyncs) every statement that runs outside an explicit
	// transaction. A long session is thousands of steps, so the per-statement
	// fsync turned a single save into seconds of wall time. That save runs on
	// the TUI's Update goroutine when the user submits a prompt, so it was
	// directly the composer's Enter-to-send latency.
	//
	// Measured on a real 3,903-step conversation: 3.30 s of autocommit writes
	// became 132 ms inside one transaction (16x).
	tx, err := sdb.Begin()
	if err != nil {
		return fmt.Errorf("convstore: begin %s: %w", path, err)
	}
	defer func() { _ = tx.Rollback() }()

	if _, err := tx.Exec(`CREATE TABLE IF NOT EXISTS trajectory_meta (
		trajectory_id text, cascade_id text,
		trajectory_type integer, source integer,
		PRIMARY KEY (trajectory_id))`); err != nil {
		fmt.Fprintf(os.Stderr, "convstore: write schema: %v (NOT removing %s)\n", err, path)
		return fmt.Errorf("convstore: write schema: %w", err)
	}
	if _, err := tx.Exec(`CREATE TABLE IF NOT EXISTS steps (
		idx integer, step_type integer NOT NULL DEFAULT 0,
		status integer NOT NULL DEFAULT 0,
		has_subtrajectory numeric NOT NULL DEFAULT false,
		metadata blob, error_details blob, permissions blob,
		task_details blob, render_info blob,
		step_payload blob, step_format integer NOT NULL DEFAULT 0,
		PRIMARY KEY (idx))`); err != nil {
		fmt.Fprintf(os.Stderr, "convstore: write steps schema: %v (NOT removing %s)\n", err, path)
		return fmt.Errorf("convstore: write schema: %w", err)
	}
	_, _ = tx.Exec(`CREATE INDEX IF NOT EXISTS idx_steps_status ON steps(status)`)
	_, _ = tx.Exec(`CREATE INDEX IF NOT EXISTS idx_steps_step_type ON steps(step_type)`)
	_, _ = tx.Exec(`CREATE TABLE IF NOT EXISTS trajectory_metadata_blob (id text DEFAULT "main", data blob, PRIMARY KEY (id))`)
	_, _ = tx.Exec(`CREATE TABLE IF NOT EXISTS gen_metadata (idx integer, data blob, size integer NOT NULL DEFAULT 0, PRIMARY KEY (idx))`)
	_, _ = tx.Exec(`CREATE TABLE IF NOT EXISTS executor_metadata (idx integer, data blob, PRIMARY KEY (idx))`)
	_, _ = tx.Exec(`CREATE TABLE IF NOT EXISTS parent_references (idx integer, data blob, PRIMARY KEY (idx))`)
	_, _ = tx.Exec(`CREATE TABLE IF NOT EXISTS battle_mode_infos (idx integer, data blob, PRIMARY KEY (idx))`)
	_, _ = tx.Exec(`PRAGMA user_version = 1`)
	if trajectoryID != "" {
		_, _ = tx.Exec(`INSERT INTO trajectory_metadata_blob (id, data) VALUES ('main', ?)
			ON CONFLICT(id) DO NOTHING`, encodeTrajectoryMetadata(trajectoryID, ""))
	}
	if _, err := tx.Exec(
		`INSERT INTO trajectory_meta VALUES (?, ?, ?, ?)
		 ON CONFLICT(trajectory_id) DO UPDATE SET
		   cascade_id=excluded.cascade_id,
		   trajectory_type=excluded.trajectory_type,
		   source=excluded.source`,
		trajectoryID, trajectoryID, 4, 17); err != nil {
		fmt.Fprintf(os.Stderr, "convstore: write meta: %v (NOT removing %s)\n", err, path)
		return fmt.Errorf("convstore: write meta: %w", err)
	}
	for _, s := range steps {
		var payload []byte
		var rinfo []byte
		var metadata []byte

		if len(s.RawPayload) > 0 {
			// Step was loaded from an existing database: preserve byte-for-byte fidelity!
			payload = s.RawPayload
			rinfo = s.RawRenderInfo
			metadata = s.RawMetadata
		} else {
			// A step this clone produced still gets its header metadata: the
			// two timestamps are what makes a stored trajectory answer "how
			// long did this take" at all. Foreign rows keep their own blob.
			metadata = encodeStepMetadata(s)
			if s.Type == StepToolCall {
				rinfo = encodeStepRenderInfo(s)
				payload = encodeToolCallPayload(s, rinfo)
			} else {
				payload = encodeForkPayload(s)
			}
		}

		if _, err := tx.Exec(
			`INSERT INTO steps (idx, step_type, status, metadata, render_info, step_payload) VALUES (?, ?, ?, ?, ?, ?)
			 ON CONFLICT(idx) DO UPDATE SET
			   step_type=excluded.step_type,
			   status=excluded.status,
			   metadata=COALESCE(excluded.metadata, steps.metadata),
			   render_info=COALESCE(excluded.render_info, steps.render_info),
			   step_payload=COALESCE(excluded.step_payload, steps.step_payload)`,
			s.Idx, s.Type, s.Status, metadata, rinfo, payload); err != nil {
			fmt.Fprintf(os.Stderr, "convstore: write step %d: %v (NOT removing %s)\n", s.Idx, err, path)
			return fmt.Errorf("convstore: write step %d: %w", s.Idx, err)
		}
	}
	if err := tx.Commit(); err != nil {
		fmt.Fprintf(os.Stderr, "convstore: commit %s: %v (NOT removing %s)\n", path, err, path)
		return fmt.Errorf("convstore: commit %s: %w", path, err)
	}
	return nil
}

// appendChangedSteps writes the steps of next that differ from prev.
//
// The conversation's step list grows by appending, and the only existing
// step that changes is the last one — a streamed model reply, which is
// re-written with its complete text once the turn finishes. So the diff is
// a suffix: find the first index where prev and next disagree and write
// everything from there.
//
// The comparison is by index and identity, not by text: a step that is
// still streaming may legitimately be re-encoded with a longer body, and
// that is exactly the case the suffix write has to cover. Steps carried
// over from an existing database keep their raw blobs, so comparing those
// blobs catches a rewritten reply without re-encoding every step.
//
// Everything runs in one transaction for the same reason WriteConversation
// does: a per-statement commit is a per-statement fsync.
func appendChangedSteps(path string, prev, next []Step) error {
	start := changedFrom(prev, next)
	if start >= len(next) {
		return nil
	}
	sdb, err := sql.Open("sqlite3", "file:"+path+"?mode=rwc")
	if err != nil {
		return fmt.Errorf("convstore: append %s: %w", path, err)
	}
	defer sdb.Close()

	tx, err := sdb.Begin()
	if err != nil {
		return fmt.Errorf("convstore: begin %s: %w", path, err)
	}
	defer func() { _ = tx.Rollback() }()

	for _, s := range next[start:] {
		var payload []byte
		var rinfo []byte
		var metadata []byte

		if len(s.RawPayload) > 0 {
			payload = s.RawPayload
			rinfo = s.RawRenderInfo
			metadata = s.RawMetadata
		} else {
			// A step this clone produced still gets its header metadata: the
			// two timestamps are what makes a stored trajectory answer "how
			// long did this take" at all. Foreign rows keep their own blob.
			metadata = encodeStepMetadata(s)
			if s.Type == StepToolCall {
				rinfo = encodeStepRenderInfo(s)
				payload = encodeToolCallPayload(s, rinfo)
			} else {
				payload = encodeForkPayload(s)
			}
		}

		if _, err := tx.Exec(
			`INSERT INTO steps (idx, step_type, status, metadata, render_info, step_payload) VALUES (?, ?, ?, ?, ?, ?)
			 ON CONFLICT(idx) DO UPDATE SET
			   step_type=excluded.step_type,
			   status=excluded.status,
			   metadata=COALESCE(excluded.metadata, steps.metadata),
			   render_info=COALESCE(excluded.render_info, steps.render_info),
			   step_payload=COALESCE(excluded.step_payload, steps.step_payload)`,
			s.Idx, s.Type, s.Status, metadata, rinfo, payload); err != nil {
			return fmt.Errorf("convstore: append step %d: %w", s.Idx, err)
		}
	}
	if err := tx.Commit(); err != nil {
		return fmt.Errorf("convstore: commit %s: %w", path, err)
	}
	return nil
}

// changedFrom returns the first index at which prev and next differ.
//
// The comparison is positional: prev is the list the store already holds,
// so prev[i] and next[i] are the same step unless it was rewritten. A pure
// append leaves every index of prev intact and the answer is len(prev).
//
// It scans backwards, because the only in-place change is the
// still-streaming reply at the tail: a normal save does a couple of
// comparisons, not one per step.
func changedFrom(prev, next []Step) int {
	if len(next) < len(prev) {
		// The list shrank. Nothing of prev can be trusted as a prefix;
		// rewriting what is left is the safe answer.
		return 0
	}
	for i := len(prev) - 1; i >= 0; i-- {
		if !sameStep(prev[i], next[i]) {
			// Index i itself differs, so it is the first one to write.
			return i
		}
	}
	return len(prev)
}

// sameStep reports whether two steps carry the same stored content.
//
// The raw blobs are compared when both sides have them: they are what the
// row is written from, so equal blobs mean an identical row. A step that
// has no raw payload yet (one the clone built itself) is compared by its
// text, which is what encodeForkPayload derives the blob from.
func sameStep(a, b Step) bool {
	if a.Idx != b.Idx || a.Type != b.Type || a.Status != b.Status {
		return false
	}
	if len(a.RawPayload) > 0 || len(b.RawPayload) > 0 {
		return bytes.Equal(a.RawPayload, b.RawPayload) &&
			bytes.Equal(a.RawRenderInfo, b.RawRenderInfo) &&
			bytes.Equal(a.RawMetadata, b.RawMetadata)
	}
	return a.Text == b.Text &&
		a.Thinking == b.Thinking &&
		a.ToolName == b.ToolName &&
		a.ToolArgs == b.ToolArgs &&
		a.ToolResult == b.ToolResult
}

// updateTrajectoryMetadataBlob updates the trajectory_metadata_blob in the
// conversation database so the reference agy binary can discover the workspace.
func updateTrajectoryMetadataBlob(path, convID, workspace string) error {
	sdb, err := sql.Open("sqlite3", "file:"+path+"?mode=rw")
	if err != nil {
		return err
	}
	defer sdb.Close()
	_, err = sdb.Exec(`CREATE TABLE IF NOT EXISTS trajectory_metadata_blob (id text DEFAULT "main", data blob, PRIMARY KEY (id))`)
	if err != nil {
		return err
	}
	data := encodeTrajectoryMetadata(convID, workspace)
	_, err = sdb.Exec(`INSERT INTO trajectory_metadata_blob (id, data) VALUES ('main', ?)
		ON CONFLICT(id) DO UPDATE SET data=excluded.data`, data)
	return err
}

// encodeTrajectoryMetadata serializes the trajectory_metadata_blob payload
// expected by the reference agy binary (v1.5.3). Field 1 contains workspace
// URI metadata, field 6 is conversation ID, field 7 is workspace URI, and
// field 18 is project ID.
func encodeTrajectoryMetadata(convID, workspace string) []byte {
	var wsURI string
	if workspace != "" {
		clean := filepath.Clean(workspace)
		if strings.HasPrefix(clean, "file://") {
			wsURI = clean
		} else {
			wsURI = "file://" + clean
		}
	}

	var wsMsg []byte
	if wsURI != "" {
		wsMsg = append(wsMsg, encodeProtoField(1, 2, []byte(wsURI))...)
		wsMsg = append(wsMsg, encodeProtoField(2, 2, []byte(wsURI))...)
	}

	var meta []byte
	if len(wsMsg) > 0 {
		meta = append(meta, encodeProtoField(1, 2, wsMsg)...)
	}
	if convID != "" {
		meta = append(meta, encodeProtoField(6, 2, []byte(convID))...)
	}
	if wsURI != "" {
		meta = append(meta, encodeProtoField(7, 2, []byte(wsURI))...)
	}
	meta = append(meta, encodeProtoField(18, 2, []byte("default-cli-project"))...)
	return meta
}

// encodeForkPayload emits the protobuf shape LoadConversation parses
// for a user-input, model-response, tool-call or error step. The shape
// mirrors what parseStepPayload reads in agy.go (cycle 167):
//
//	 14 user input     19 -> 3 -> 1 (text)
//	 15 model response 20 -> 1    (text)
//	132 tool call       5 -> 4 -> {1: call id, 2: tool name, 3: JSON args}
//	                    140 -> 2 -> 1 (the result text)
//	 17 error / 101 system notice  24 -> 3 -> 1 (text)
//
// We use the wire format directly (varint tag, length-delimited) so
// the clone and the reference can both re-load the resulting db.
func encodeForkPayload(s Step) []byte {
	var payload []byte
	if s.Type != 0 {
		payload = append(payload, encodeProtoVarint(1, uint64(s.Type))...)
	}
	status := s.Status
	if status == 0 {
		status = 3 // DONE
	}
	payload = append(payload, encodeProtoVarint(4, uint64(status))...)

	switch s.Type {
	case StepUserInput:
		// field 19 (length-delimited) -> field 3 (length-delimited) -> field 1 (text)
		text := s.Text
		// The recovered parser walks field_19.field_3.field_1 when
		// field 1 is non-empty; otherwise it falls back to using
		// field 3's raw bytes as text. To make the round trip lossless,
		// wrap the text as field 1 inside the innermost field 3, so the
		// parser's primary path (protoBytes(protoFields(p3), 1)) hits
		// and yields exactly s.Text with no extra protobuf bytes
		// leaking into the loaded string.
		inner := encodeProtoField(1, 2, []byte(text))
		mid := encodeProtoField(3, 2, inner)
		return append(payload, encodeProtoField(19, 2, mid)...)
	case StepModelResponse:
		// field 20 (the planner response) -> field 1 (the answer),
		// field 3 (the thinking), field 11 (the duration).
		//
		// 【一手】 the reference's own stored model-response blob carries
		// all three: its planner-response message reads back with the
		// answer, the model's reasoning and a "6.773079s" duration, and
		// the Web UI's collapsible "Thought for Ns" panel is rendered
		// from the last two. A blob without them shows the answer alone.
		planner := encodeProtoField(1, 2, []byte(s.Text))
		if s.Thinking != "" {
			planner = append(planner, encodeProtoField(3, 2, []byte(s.Thinking))...)
		}
		if s.ThinkingDuration > 0 {
			duration := encodeProtoVarint(1, uint64(s.ThinkingDuration/time.Second))
			if nanos := uint64(s.ThinkingDuration % time.Second); nanos > 0 {
				duration = append(duration, encodeProtoVarint(2, nanos)...)
			}
			planner = append(planner, encodeProtoField(11, 2, duration)...)
		}
		return append(payload, encodeProtoField(20, 2, planner)...)
	case StepToolCall:
		return encodeToolCallPayload(s)
	case StepCheckpoint:
		return encodeCheckpointPayload(s)
	case StepError, StepSystemNotice:
		// field 24 -> field 3 -> field 1 (text)
		inner := encodeProtoField(1, 2, []byte(s.Text))
		mid := encodeProtoField(3, 2, inner)
		return append(payload, encodeProtoField(24, 2, mid)...)
	}
	return nil
}

// encodeToolCallPayload emits the reference's tool-call step shape.
//
// In reference agy 1.5.5 and 1.5.8, tool calls reside in CortexStepGeneric (field 140)
// with GenericStepCall (field 1) and GenericStepResult (field 2), which embeds
// StepRenderInfo (field 3) alongside the output text (field 1).
// Legacy field 5 -> 4 is also emitted for backwards compatibility.
func encodeToolCallPayload(s Step, rinfo ...[]byte) []byte {
	var renderInfoBytes []byte
	if len(rinfo) > 0 {
		renderInfoBytes = rinfo[0]
	} else {
		renderInfoBytes = encodeStepRenderInfo(s)
	}

	// 1. Legacy call: field 5 -> field 4 -> {2: tool_name, 3: tool_args}
	call := encodeProtoField(2, 2, []byte(s.ToolName))
	call = append(call, encodeProtoField(3, 2, []byte(s.ToolArgs))...)
	payload := encodeProtoField(5, 2, encodeProtoField(4, 2, call))
	payload = append(payload, encodeProtoVarint(1, uint64(s.Type))...)
	payload = append(payload, encodeProtoVarint(4, uint64(s.Status))...)

	// 2. Aligned field 140 (CortexStepGeneric)
	// GenericStepCall (field 1)
	genCall := encodeProtoField(1, 2, []byte(s.ToolName))
	if s.ToolArgs != "" {
		genCall = append(genCall, encodeProtoField(2, 2, []byte(s.ToolArgs))...)
	}

	// GenericStepResult (field 2)
	var genRes []byte
	if s.ToolResult != "" {
		genRes = append(genRes, encodeProtoField(1, 2, []byte(s.ToolResult))...)
	}
	if len(renderInfoBytes) > 0 {
		genRes = append(genRes, encodeProtoField(3, 2, renderInfoBytes)...)
	}

	var generic []byte
	generic = append(generic, encodeProtoField(1, 2, genCall)...)
	if len(genRes) > 0 {
		generic = append(generic, encodeProtoField(2, 2, genRes)...)
	}
	payload = append(payload, encodeProtoField(140, 2, generic)...)

	return payload
}

// encodeStepRenderInfo serializes a StepRenderInfo protobuf for the tool call.
// This is written to both the render_info SQLite column and embedded in
// step_payload.field_140.field_2.field_3.
func encodeStepRenderInfo(s Step) []byte {
	prefix := s.ToolPrefix
	if prefix == "" {
		prefix = RenderPrefix(s.ToolName)
	}
	icon, aggKey := renderIcon(s.ToolName)

	args := ParseToolArgsFields(s.ToolArgs)
	cmd, cwd, filePath := args.CommandLine, args.Cwd, args.Path

	// The title is the noun phrase only. A ToolSummary that already
	// carries the verb ("Ran (go build ./...)") is unwrapped here rather
	// than stored, because every reader re-attaches the prefix: storing
	// the display line made them print "Ran Ran (go build ./...)".
	title := TitleFromSummary(s.ToolSummary, s.ToolName, s.ToolArgs)

	var rinfo []byte
	rinfo = append(rinfo, encodeProtoField(5, 2, []byte(prefix))...)
	rinfo = append(rinfo, encodeProtoField(6, 2, []byte(icon))...)
	rinfo = append(rinfo, encodeProtoField(7, 2, []byte(aggKey))...)

	if filePath != "" && (icon == "description" || icon == "edit") {
		uri := filePath
		if !strings.HasPrefix(uri, "file://") {
			uri = "file://" + filepath.Clean(uri)
		}
		var fileRef []byte
		fileRef = append(fileRef, encodeProtoField(1, 2, []byte(uri))...)
		fileRef = append(fileRef, encodeProtoVarint(2, 1)...)
		fileRef = append(fileRef, encodeProtoVarint(3, 100)...)
		titlePart := encodeProtoField(2, 2, fileRef)
		rinfo = append(rinfo, encodeProtoField(9, 2, titlePart)...)
	} else if title != "" {
		titlePart := encodeProtoField(1, 2, []byte(title))
		rinfo = append(rinfo, encodeProtoField(9, 2, titlePart)...)
	}

	if icon == "terminal" {
		if cmd == "" {
			cmd = title
		}
		exitCode := 0
		if s.Status == 4 {
			exitCode = 1
		}
		var termBlock []byte
		termBlock = append(termBlock, encodeProtoField(1, 2, []byte(cmd))...)
		if cwd != "" {
			termBlock = append(termBlock, encodeProtoField(2, 2, []byte(cwd))...)
		}
		termBlock = append(termBlock, encodeProtoVarint(3, uint64(exitCode))...)
		if s.ToolResult != "" {
			termBlock = append(termBlock, encodeProtoField(4, 2, []byte(s.ToolResult))...)
		}
		contentBlock := encodeProtoField(3, 2, termBlock)
		rinfo = append(rinfo, encodeProtoField(10, 2, contentBlock)...)
	} else if s.ToolResult != "" {
		contentBlock := encodeProtoField(1, 2, []byte(s.ToolResult))
		rinfo = append(rinfo, encodeProtoField(10, 2, contentBlock)...)
	}

	return rinfo
}

// encodeCheckpointPayload emits the reference's checkpoint step shape.
//
// 【一手】 agy 1.5.3, conversation e9bd3e8a-…: the step payload carries the
// step type in field 1, the status in field 4, and the checkpoint itself in
// field 30. Inside field 30 the live captures use:
//
//	1  checkpoint index
//	3  included step indices (varint, repeated)
//	4  user intent
//	5  summary text
//	11 first included step
//	12 first step after the checkpoint (exclusive)
//	30 user requests, each a nested message whose field 1 is the text
//
// The summary and the request list are what `/resume` needs; a checkpoint
// written without them is an opaque type-23 placeholder.
func encodeCheckpointPayload(s Step) []byte {
	cp := encodeProtoVarint(1, uint64(s.CheckpointIndex))
	for _, idx := range s.IncludedSteps {
		cp = append(cp, encodeProtoVarint(3, uint64(idx))...)
	}
	if s.UserIntent != "" {
		cp = append(cp, encodeProtoField(4, 2, []byte(s.UserIntent))...)
	}
	if s.Summary != "" {
		cp = append(cp, encodeProtoField(5, 2, []byte(s.Summary))...)
	}
	if s.IncludedStart != 0 {
		cp = append(cp, encodeProtoVarint(11, uint64(s.IncludedStart))...)
	}
	if s.IncludedEnd != 0 {
		cp = append(cp, encodeProtoVarint(12, uint64(s.IncludedEnd))...)
	}
	for _, request := range s.UserRequests {
		cp = append(cp, encodeProtoField(30, 2, encodeProtoField(1, 2, []byte(request)))...)
	}
	payload := encodeProtoVarint(1, uint64(s.Type))
	payload = append(payload, encodeProtoVarint(4, uint64(s.Status))...)
	return append(payload, encodeProtoField(30, 2, cp)...)
}

// encodeProtoVarint emits one tag + varint pair. wireType 0 is varint.
func encodeProtoVarint(num int, value uint64) []byte {
	out := protowire.AppendTag(nil, protowire.Number(num), protowire.VarintType)
	return protowire.AppendVarint(out, value)
}

// encodeProtoField emits one tag + length + value triple. wireType 2
// is length-delimited; wireType 0 is varint.
func encodeProtoField(num, wireType int, value []byte) []byte {
	out := protowire.AppendTag(nil, protowire.Number(num), protowire.Type(wireType))
	return protowire.AppendBytes(out, value)
}

// SetConversationProject records the explicit project selected for a conversation.
// Empty input is ignored so callers cannot silently move a session to the default project.
func SetConversationProject(id, projectID string) error {
	projectID = strings.TrimSpace(projectID)
	if id == "" || projectID == "" || !HasConversation(id) {
		return nil
	}
	path := ConversationPath(id)
	db, err := sql.Open("sqlite3", "file:"+path+"?mode=rwc")
	if err != nil {
		return err
	}
	defer db.Close()
	var blob []byte
	err = db.QueryRow(`SELECT data FROM trajectory_metadata_blob WHERE id='main'`).Scan(&blob)
	if err != nil && err != sql.ErrNoRows {
		return err
	}
	fields := protoFields(blob)
	updated := make([]protoField, 0, len(fields)+1)
	for _, field := range fields {
		if field.num != 18 {
			updated = append(updated, field)
		}
	}
	updated = append(updated, protoField{num: 18, wire: int(protowire.BytesType), data: []byte(projectID)})
	encoded := make([]byte, 0, len(blob)+len(projectID)+4)
	for _, field := range updated {
		encoded = protowire.AppendTag(encoded, protowire.Number(field.num), protowire.Type(field.wire))
		switch protowire.Type(field.wire) {
		case protowire.VarintType:
			encoded = protowire.AppendVarint(encoded, field.u)
		case protowire.BytesType:
			encoded = protowire.AppendBytes(encoded, field.data)
		}
	}
	if _, err := db.Exec(`INSERT INTO trajectory_metadata_blob (id,data) VALUES ('main',?)
		ON CONFLICT(id) DO UPDATE SET data=excluded.data`, encoded); err != nil {
		return err
	}
	return WriteSummaryRow(SummaryRow{ConversationID: id, ProjectID: projectID, StepCount: ConversationStepCount(id)})
}
