package convstore

import (
	"database/sql"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestHistoryPersistence(t *testing.T) {
	tempHome := t.TempDir()
	t.Setenv("ANTIGRAVITY_HOME", tempHome)

	// Append two entries
	e1 := HistoryEntry{
		Display:   "hello agy",
		Workspace: "/workspace/test",
	}
	if err := AppendHistoryEntry(e1); err != nil {
		t.Fatalf("AppendHistoryEntry: %v", err)
	}

	e2 := HistoryEntry{
		Display:        "/help",
		Workspace:      "/workspace/test",
		ConversationID: "conv-123",
	}
	if err := AppendHistoryEntry(e2); err != nil {
		t.Fatalf("AppendHistoryEntry: %v", err)
	}

	// Verify file content
	histPath := filepath.Join(tempHome, "history.jsonl")
	data, err := os.ReadFile(histPath)
	if err != nil {
		t.Fatalf("ReadFile history.jsonl: %v", err)
	}

	// Load history
	prompts := LoadHistory("/workspace/test", 10)
	if len(prompts) != 2 {
		t.Fatalf("got %d prompts, want 2", len(prompts))
	}
	if prompts[0] != "hello agy" || prompts[1] != "/help" {
		t.Fatalf("prompts = %v", prompts)
	}

	entries := LoadHistoryEntries("/workspace/test", 10)
	if len(entries) != 2 {
		t.Fatalf("got %d entries, want 2", len(entries))
	}
	if entries[0].Display != "hello agy" || entries[1].Display != "/help" {
		t.Fatalf("entries = %+v", entries)
	}
	if entries[1].ConversationID != "conv-123" {
		t.Errorf("ConversationID = %q, want conv-123", entries[1].ConversationID)
	}

	// Mismatched workspace should return empty
	if other := LoadHistoryEntries("/other/ws", 10); len(other) != 0 {
		t.Errorf("expected 0 entries for other workspace, got %d", len(other))
	}

	// Verify JSON structure of second line
	lines := splitLines(string(data))
	if len(lines) < 2 {
		t.Fatalf("lines = %v", lines)
	}
	var parsed map[string]any
	if err := json.Unmarshal([]byte(lines[1]), &parsed); err != nil {
		t.Fatalf("Unmarshal: %v", err)
	}
	if parsed["display"] != "/help" {
		t.Errorf("display = %v, want /help", parsed["display"])
	}
	if parsed["type"] != "slash_command" {
		t.Errorf("type = %v, want slash_command", parsed["type"])
	}
	if parsed["conversationId"] != "conv-123" {
		t.Errorf("conversationId = %v, want conv-123", parsed["conversationId"])
	}
}

func TestSaveConversation(t *testing.T) {
	tempHome := t.TempDir()
	t.Setenv("ANTIGRAVITY_HOME", tempHome)

	convID := "test-conv-uuid"
	ws := "/workspace/openagy"
	steps := []Step{
		{Idx: 0, Type: StepUserInput, Status: 3, Text: "first prompt"},
		{Idx: 1, Type: StepModelResponse, Status: 3, Text: "first answer"},
	}

	if err := SaveConversation(convID, ws, steps); err != nil {
		t.Fatalf("SaveConversation: %v", err)
	}

	// 1. Verify db was created and can be loaded
	dbPath := filepath.Join(tempHome, "conversations", convID+".db")
	c, err := LoadConversation(dbPath)
	if err != nil {
		t.Fatalf("LoadConversation: %v", err)
	}
	if len(c.Steps) != 2 {
		t.Fatalf("loaded steps = %d, want 2", len(c.Steps))
	}
	if c.Steps[0].Text != "first prompt" || c.Steps[1].Text != "first answer" {
		t.Fatalf("unexpected step texts: %+v", c.Steps)
	}

	// 2. Verify last_conversations.json
	lastPath := filepath.Join(tempHome, "cache", "last_conversations.json")
	lastData, err := os.ReadFile(lastPath)
	if err != nil {
		t.Fatalf("ReadFile last_conversations.json: %v", err)
	}
	var lastMap map[string]string
	if err := json.Unmarshal(lastData, &lastMap); err != nil {
		t.Fatalf("Unmarshal last_conversations: %v", err)
	}
	if lastMap[ws] != convID {
		t.Errorf("lastMap[%q] = %q, want %q", ws, lastMap[ws], convID)
	}

	// 3. Verify conversation_metadata.json
	metaPath := filepath.Join(tempHome, "cache", "conversation_metadata.json")
	metaData, err := os.ReadFile(metaPath)
	if err != nil {
		t.Fatalf("ReadFile conversation_metadata.json: %v", err)
	}
	var metaFile struct {
		Conversations map[string]struct {
			Summary struct {
				ID            string   `json:"ID"`
				Preview       string   `json:"Preview"`
				NumSteps      int      `json:"NumSteps"`
				WorkspaceURIs []string `json:"WorkspaceURIs"`
			} `json:"summary"`
		} `json:"conversations"`
	}
	if err := json.Unmarshal(metaData, &metaFile); err != nil {
		t.Fatalf("Unmarshal metadata: %v", err)
	}
	entry, ok := metaFile.Conversations[convID]
	if !ok {
		t.Fatalf("entry not found in metadata")
	}
	if entry.Summary.Preview != "first prompt" {
		t.Errorf("preview = %q, want 'first prompt'", entry.Summary.Preview)
	}
	if entry.Summary.NumSteps != 2 {
		t.Errorf("numSteps = %d, want 2", entry.Summary.NumSteps)
	}

	// 4. Verify ListConversations discovers the saved conversation
	list, err := ListConversations()
	if err != nil {
		t.Fatalf("ListConversations: %v", err)
	}
	found := false
	for _, item := range list {
		if item.ID == convID {
			found = true
			if item.Title != "first prompt" {
				t.Errorf("item.Title = %q, want 'first prompt'", item.Title)
			}
			if item.StepCount != 2 {
				t.Errorf("item.StepCount = %d, want 2", item.StepCount)
			}
			break
		}
	}
	if !found {
		t.Fatalf("conversation %q not found in ListConversations: %+v", convID, list)
	}

	// 5. Verify conversation_summaries.db contains the columns expected by agy /resume:
	// app_data_dir = 'antigravity-cli', project_id = 'default-cli-project',
	// status = 'CASCADE_RUN_STATUS_IDLE', and space-separated last_modified_time.
	sumDB, err := Open(filepath.Join(tempHome, "conversation_summaries.db"))
	if err != nil {
		t.Fatalf("Open conversation_summaries.db: %v", err)
	}
	defer sumDB.Close()
	var rowFound bool
	_ = sumDB.Scan("conversation_summaries", func(r *Row) error {
		if r.Text("conversation_id") == convID {
			rowFound = true
			if got := r.Text("app_data_dir"); got != "antigravity-cli" {
				t.Errorf("app_data_dir = %q, want 'antigravity-cli'", got)
			}
			if got := r.Text("project_id"); got != "default-cli-project" {
				t.Errorf("project_id = %q, want 'default-cli-project'", got)
			}
			if got := r.Text("status"); got != "CASCADE_RUN_STATUS_IDLE" {
				t.Errorf("status = %q, want 'CASCADE_RUN_STATUS_IDLE'", got)
			}
			modTime := r.Text("last_modified_time")
			if strings.Contains(modTime, "T") {
				t.Errorf("last_modified_time contains 'T': %q, want space-separated", modTime)
			}
		}
		return nil
	})
	if !rowFound {
		t.Fatalf("row for %q not found in conversation_summaries.db", convID)
	}

	// 6. Verify annotations/<id>.pbtxt exists and has expected format
	annPath := filepath.Join(tempHome, "annotations", convID+".pbtxt")
	annBytes, err := os.ReadFile(annPath)
	if err != nil {
		t.Fatalf("ReadFile annotation: %v", err)
	}
	if string(annBytes) != "title:\"first prompt\"\n" {
		t.Errorf("annotation = %q, want 'title:\"first prompt\"\\n'", string(annBytes))
	}

	// 7. Verify trajectory_metadata_blob exists in conversation db
	cDB, err := Open(dbPath)
	if err != nil {
		t.Fatalf("Open conversation db: %v", err)
	}
	defer cDB.Close()
	var metaFound bool
	_ = cDB.Scan("trajectory_metadata_blob", func(r *Row) error {
		if r.Text("id") == "main" {
			metaFound = true
			data := r.Bytes("data")
			if len(data) == 0 {
				t.Errorf("trajectory_metadata_blob data is empty")
			}
		}
		return nil
	})
	if !metaFound {
		t.Fatalf("trajectory_metadata_blob row 'main' not found in %s", dbPath)
	}
}

func splitLines(s string) []string {
	var out []string
	start := 0
	for i := 0; i < len(s); i++ {
		if s[i] == '\n' {
			out = append(out, s[start:i])
			start = i + 1
		}
	}
	if start < len(s) {
		out = append(out, s[start:])
	}
	return out
}

func TestConversationsFTS_InteropWithAgyResume(t *testing.T) {
	tempHome := t.TempDir()
	t.Setenv("ANTIGRAVITY_HOME", tempHome)

	convID := "test-conv-fts-interop"
	ws := "/workspace/openagy"
	steps := []Step{
		{Idx: 0, Type: StepUserInput, Status: 3, Text: "How do I configure MCP servers in pigasus?"},
		{Idx: 1, Type: StepModelResponse, Status: 3, Text: "You can configure MCP servers in ~/.gemini/config/mcp.json or via /mcp command."},
	}

	if err := SaveConversation(convID, ws, steps); err != nil {
		t.Fatalf("SaveConversation: %v", err)
	}

	sumDBPath := filepath.Join(tempHome, "conversation_summaries.db")
	db, err := openSummariesDB("file:" + sumDBPath + "?mode=ro")
	if err != nil {
		t.Fatalf("Open conversation_summaries.db: %v", err)
	}
	defer db.Close()

	// 1. Verify agy 1.5.14 searchRecency query finds the conversation at the top of the list
	query := `SELECT conversation_id, title, workspace, last_modified_time, archived
		FROM conversations_fts
		WHERE chunk_index = -1 AND step_count > 0
		  AND NOT EXISTS (SELECT 1 FROM conversation_parents p WHERE p.conversation_id = conversations_fts.conversation_id)
		ORDER BY archived ASC, last_modified_time DESC
		LIMIT 10`
	rows, err := db.Query(query)
	if err != nil {
		t.Fatalf("agy searchRecency query failed: %v", err)
	}
	defer rows.Close()

	var foundHeader bool
	for rows.Next() {
		var id, title, workspace, lmt string
		var archived int
		if err := rows.Scan(&id, &title, &workspace, &lmt, &archived); err != nil {
			t.Fatalf("Scan: %v", err)
		}
		if id == convID {
			foundHeader = true
			if title != "How do I configure MCP servers in pigasus?" {
				t.Errorf("title = %q, want user prompt", title)
			}
			if workspace != "openagy" {
				t.Errorf("workspace = %q, want 'openagy'", workspace)
			}
			if lmt == "" || lmt == "0" {
				t.Errorf("last_modified_time = %q, want non-zero nanoseconds", lmt)
			}
			if archived != 0 {
				t.Errorf("archived = %d, want 0", archived)
			}
		}
	}
	if !foundHeader {
		t.Fatalf("conversation %q not returned by agy searchRecency query", convID)
	}

	// 2. Verify agy 1.5.14 full-text search query matches content
	var searchID string
	err = db.QueryRow(`SELECT conversation_id FROM conversations_fts WHERE conversations_fts MATCH ? AND chunk_index = 0`, "configure").Scan(&searchID)
	if err != nil {
		t.Fatalf("FTS MATCH 'configure' failed: %v", err)
	}
	if searchID != convID {
		t.Errorf("searchID = %q, want %q", searchID, convID)
	}

	// 3. Verify WriteSummariesTitle updates title in conversations_fts
	if err := WriteSummariesTitle(convID, "Custom Renamed Title"); err != nil {
		t.Fatalf("WriteSummariesTitle: %v", err)
	}
	var ftsTitle string
	err = db.QueryRow(`SELECT title FROM conversations_fts WHERE conversation_id = ? AND chunk_index = -1`, convID).Scan(&ftsTitle)
	if err != nil {
		t.Fatalf("Query updated title: %v", err)
	}
	if ftsTitle != "Custom Renamed Title" {
		t.Errorf("ftsTitle = %q, want 'Custom Renamed Title'", ftsTitle)
	}

	// 4. Verify removeConversationFromIndex cleans up conversations_fts
	removeConversationFromIndex(sumDBPath, convID)
	var count int
	_ = db.QueryRow(`SELECT count(*) FROM conversations_fts WHERE conversation_id = ?`, convID).Scan(&count)
	if count != 0 {
		t.Errorf("conversations_fts count after remove = %d, want 0", count)
	}
}

// TestConversationProjectUpdatePreservesMetadata checks both durable project fields and unrelated blob fields.
func TestConversationProjectUpdatePreservesMetadata(t *testing.T) {
	root := t.TempDir()
	t.Setenv("ANTIGRAVITY_HOME", root)
	const id = "project-metadata"
	if err := SaveConversation(id, "/workspace/project", []Step{{Type: StepUserInput, Status: 3, Text: "Keep context"}}); err != nil {
		t.Fatal(err)
	}
	path := ConversationPath(id)
	db, err := sql.Open("sqlite3", "file:"+path+"?mode=rwc")
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	var before []byte
	if err := db.QueryRow(`SELECT data FROM trajectory_metadata_blob WHERE id='main'`).Scan(&before); err != nil {
		t.Fatal(err)
	}
	withExtra := append(append([]byte(nil), before...), encodeProtoField(99, 2, []byte("preserve me"))...)
	if _, err := db.Exec(`UPDATE trajectory_metadata_blob SET data=? WHERE id='main'`, withExtra); err != nil {
		t.Fatal(err)
	}
	if err := SetConversationProject(id, "workspace-project"); err != nil {
		t.Fatal(err)
	}
	var after []byte
	if err := db.QueryRow(`SELECT data FROM trajectory_metadata_blob WHERE id='main'`).Scan(&after); err != nil {
		t.Fatal(err)
	}
	if got := protoText(protoFields(after), 18); got != "workspace-project" {
		t.Fatalf("project = %q", got)
	}
	if got := protoText(protoFields(after), 99); got != "preserve me" {
		t.Fatal("unrelated metadata lost")
	}
	rows, err := ListSummaries()
	if err != nil {
		t.Fatal(err)
	}
	for _, row := range rows {
		if row.ConversationID == id && row.ProjectID != "workspace-project" {
			t.Fatalf("summary project = %q", row.ProjectID)
		}
	}
	if err := SetConversationProject(id, ""); err != nil {
		t.Fatal(err)
	}
	if err := db.QueryRow(`SELECT data FROM trajectory_metadata_blob WHERE id='main'`).Scan(&after); err != nil {
		t.Fatal(err)
	}
	if got := protoText(protoFields(after), 18); got != "workspace-project" {
		t.Fatal("empty update erased explicit project")
	}
}
