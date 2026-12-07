package convstore

import (
	"encoding/json"
	"os"
	"path/filepath"
	"testing"
)

// TestConversationAnnotations pins merge, explicit false, replacement and title preservation.
func TestConversationAnnotations(t *testing.T) {
	t.Setenv("ANTIGRAVITY_HOME", t.TempDir())
	ids := []string{"annotations-a", "annotations-b"}
	update := func(raw string, merge bool) {
		t.Helper()
		if err := UpdateConversationAnnotations(ids, json.RawMessage(raw), merge); err != nil {
			t.Fatal(err)
		}
	}
	update(`{"title":"original","pinned":true,"archived":true}`, true)
	for _, id := range ids {
		if err := WriteAnnotationTitle(id, "renamed"); err != nil {
			t.Fatal(err)
		}
	}
	update(`{"lastUserViewTime":"2026-12-06T08:00:00Z"}`, true)
	for _, id := range ids {
		raw, err := ReadConversationAnnotations(id)
		if err != nil {
			t.Fatal(err)
		}
		var got map[string]any
		if err := json.Unmarshal(raw, &got); err != nil {
			t.Fatal(err)
		}
		if got["title"] != "renamed" || got["archived"] != true || got["pinned"] != true || got["lastUserViewTime"] == nil {
			t.Fatalf("annotations lost on merge/title update: %s", raw)
		}
		if got := annotationTitle(StoreDir(), id); got != "renamed" {
			t.Fatalf("annotationTitle = %q", got)
		}
	}
	update(`{"archived":false}`, true)
	for _, id := range ids {
		raw, err := ReadConversationAnnotations(id)
		if err != nil {
			t.Fatal(err)
		}
		var got map[string]any
		if err := json.Unmarshal(raw, &got); err != nil {
			t.Fatal(err)
		}
		if got["archived"] != false || got["pinned"] != true {
			t.Fatalf("restore did not preserve explicit false: %s", raw)
		}
	}
	update(`{}`, false)
	for _, id := range ids {
		raw, err := ReadConversationAnnotations(id)
		if err != nil || string(raw) != "{}" {
			t.Fatalf("replacement = %s, %v", raw, err)
		}
	}
}

// TestConversationAnnotationsInvalidPathsAndCorruption ensures errors do not overwrite existing files.
func TestConversationAnnotationsInvalidPathsAndCorruption(t *testing.T) {
	t.Setenv("ANTIGRAVITY_HOME", t.TempDir())
	for _, id := range []string{"", ".", "..", "../escape", `a\b`} {
		if err := UpdateConversationAnnotations([]string{id}, json.RawMessage(`{"archived":true}`), true); err == nil {
			t.Fatalf("accepted invalid id %q", id)
		}
	}
	path := filepath.Join(StoreDir(), "annotations", "broken.pbtxt")
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte("invalid {"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := UpdateConversationAnnotations([]string{"broken"}, json.RawMessage(`{"archived":true}`), true); err == nil {
		t.Fatal("overwrote corrupt annotation")
	}
	if raw, err := ReadConversationAnnotations("missing"); err != nil || len(raw) != 0 {
		t.Fatalf("missing annotation = %s, %v", raw, err)
	}
}
