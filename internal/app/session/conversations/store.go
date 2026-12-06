package conversations

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"

	"github.com/justwasm/pigasus/internal/app/session/convstore"
)

// storeRoot is the reference's config directory, resolved through the same
// helper convstore uses so the two never disagree about which store is live.
func storeRoot() string { return convstore.StoreDir() }

// summaries reads the conversation index.
func (diskStore) Summaries() ([]convstore.Summary, error) {
	return convstore.ListSummaries()
}

// Delete removes one conversation's files: the `.db` and its -wal/-shm
// siblings.
//
// The index and metadata cache are refreshed by convstore.DeleteConversation
// where a row exists; a conversation the index never knew is removed from
// disk directly. Either way the files are gone when this returns nil.
func (diskStore) Delete(id string) error {
	if convstore.HasConversation(id) {
		err := convstore.DeleteConversation(id)
		if err == nil {
			return removeSidecars(id)
		}
		if !errors.Is(err, convstore.ErrConversationNotFound) {
			return err
		}
	}
	if err := removeSidecars(id); err != nil {
		return err
	}
	base := filepath.Join(storeRoot(), "conversations", id)
	for _, suf := range []string{".db", ".db-wal", ".db-shm", ".pb"} {
		if err := os.Remove(base + suf); err != nil && !os.IsNotExist(err) {
			return err
		}
	}
	return nil
}

// removeSidecars deletes a conversation's -wal/-shm files. SQLite recreates
// them on the next open, but leaving them behind means `list` still counts
// bytes the user just asked to reclaim.
func removeSidecars(id string) error {
	base := filepath.Join(storeRoot(), "conversations", id)
	for _, suf := range []string{".db-wal", ".db-shm"} {
		if err := os.Remove(base + suf); err != nil && !os.IsNotExist(err) {
			return err
		}
	}
	return nil
}

// readSubagentParents maps subagent conversation ids to their parent ids by
// reading the `<id>.meta.json` files.
//
// A missing directory is not an error: a store with no subagents has no such
// directory, and the reference's own list works there.
func readSubagentParents(dir string) (map[string]string, error) {
	entries, err := os.ReadDir(dir)
	if err != nil {
		if os.IsNotExist(err) {
			return map[string]string{}, nil
		}
		return nil, err
	}
	out := make(map[string]string, len(entries))
	for _, e := range entries {
		name := e.Name()
		if e.IsDir() || !strings.HasSuffix(name, ".meta.json") {
			continue
		}
		raw, err := os.ReadFile(filepath.Join(dir, name))
		if err != nil {
			continue
		}
		var meta struct {
			ConversationID string `json:"conversationId"`
			ParentID       string `json:"parentId"`
		}
		if json.Unmarshal(raw, &meta) != nil {
			continue
		}
		id := meta.ConversationID
		if id == "" {
			id = strings.TrimSuffix(name, ".meta.json")
		}
		if meta.ParentID != "" {
			out[id] = meta.ParentID
		}
	}
	return out, nil
}

// Root is the store directory.
func (diskStore) Root() string { return storeRoot() }

// SubagentParents reads the subagent metadata, the only on-disk record of
// which conversation a subagent ran under.
func (diskStore) SubagentParents() (map[string]string, error) {
	return readSubagentParents(filepath.Join(storeRoot(), "subagents"))
}

// StoreRoot is the reference's config directory, exported for the compact
// command's backup paths, which live beside conversations/ rather than under
// the Store interface.
func StoreRoot() string { return storeRoot() }
