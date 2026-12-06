package agentserver

import (
	"context"
	"encoding/json"
	"testing"

	"encoding/json/jsontext"
)

// TestInitializeAdvertisesAutoReview pins the one half of the 1.5.25
// `autoReview` bullet the reference actually sends: a boolean member of
// `agentCapabilities._meta.antigravity`, present in every mode.
//
// 【一手】 measured 2026-12-05 against agy 1.5.25 over `agy acp --stdio`:
//
//	"_meta":{"antigravity":{"tier":true,"systemPrompt":{"append":true},
//	                        "autoReview":true}}
//
// The per-call half of the bullet is deliberately not emitted; see
// acp_autoreview.go for the capture that shows the reference sends no `_meta`
// on an auto-approved tool_call.
func TestInitializeAdvertisesAutoReview(t *testing.T) {
	srv, err := New(Config{Workspace: t.TempDir(), Model: "gemini-3.8-flash"})
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	agent := NewACPV1Agent(srv, nil)
	resp, err := agent.Initialize(context.Background(), nil)
	if err != nil {
		t.Fatalf("Initialize: %v", err)
	}
	caps := resp.AgentCapabilities
	if caps == nil {
		t.Fatal("Initialize returned no agentCapabilities")
	}
	raw, ok := caps.Meta["antigravity"]
	if !ok {
		t.Fatalf("meta has no antigravity object: %+v", caps.Meta)
	}
	var meta map[string]any
	if err := json.Unmarshal([]byte(jsontext.Value(raw)), &meta); err != nil {
		t.Fatalf("antigravity meta is not an object: %s (%v)", raw, err)
	}
	if got, ok := meta["autoReview"]; !ok {
		t.Errorf("antigravity meta has no autoReview: %v", meta)
	} else if flag, isBool := got.(bool); !isBool || !flag {
		t.Errorf("autoReview = %v (%T), want true", got, got)
	}
	// The members the clone already sent must survive beside it.
	if meta["tier"] != true {
		t.Errorf("tier = %v, want true", meta["tier"])
	}
	appendMeta, ok := meta["systemPrompt"].(map[string]any)
	if !ok || appendMeta["append"] != true {
		t.Errorf("systemPrompt = %v, want {append:true}", meta["systemPrompt"])
	}
}

// TestInitializeOmitsAutoReviewFromOtherMeta keeps the flag inside the
// antigravity object: the top-level `_meta` of an initialize response must not
// grow a bare autoReview key.
func TestInitializeOmitsAutoReviewFromOtherMeta(t *testing.T) {
	srv, err := New(Config{Workspace: t.TempDir(), Model: "gemini-3.8-flash"})
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	resp, err := NewACPV1Agent(srv, nil).Initialize(context.Background(), nil)
	if err != nil {
		t.Fatalf("Initialize: %v", err)
	}
	if _, ok := resp.Meta["autoReview"]; ok {
		t.Errorf("top-level _meta carries autoReview; the reference nests it under antigravity: %+v", resp.Meta)
	}
}
