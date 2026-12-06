package models

import (
	"encoding/json"
	"testing"
)

// TestEditorAssistantThresholdRoundTrip pins insert, update, flatten and disable paths.
func TestEditorAssistantThresholdRoundTrip(t *testing.T) {
	path := writeFile(t, `{"providers":{"local":{"type":"responses","base_url":"https://synthetic.invalid/v1","future_field":"preserve","models":[]}}}`)
	ed := NewEditor(path)
	for _, threshold := range []int{80, 90, 0} {
		want := ProviderModel{ID: "count-test", CompactThreshold: 32000, CompactAssistantMessageThreshold: threshold}
		if err := ed.PutModel("local", want); err != nil {
			t.Fatal(err)
		}
		providers, err := ed.List()
		if err != nil {
			t.Fatal(err)
		}
		provider := providers["local"]
		if len(provider.Models) != 1 {
			t.Fatalf("models=%+v", provider.Models)
		}
		got := provider.Models[0]
		if got.CompactAssistantMessageThreshold != threshold || got.CompactThreshold != 32000 {
			t.Fatalf("thresholds=%+v", got)
		}
		flat := provider.Flatten()
		if len(flat) != 1 || flat[0].CompactAssistantMessageThreshold != threshold || flat[0].CompactThreshold != 32000 {
			t.Fatalf("flatten=%+v", flat)
		}
		raw := readFile(t, path)
		var doc struct {
			Providers map[string]struct {
				FutureField string                       `json:"future_field"`
				Models      []map[string]json.RawMessage `json:"models"`
			} `json:"providers"`
		}
		if err := json.Unmarshal([]byte(raw), &doc); err != nil {
			t.Fatal(err)
		}
		if doc.Providers["local"].FutureField != "preserve" {
			t.Fatal("unknown field lost")
		}
		if threshold == 0 {
			stored := doc.Providers["local"].Models
			if len(stored) != 1 {
				t.Fatalf("stored models=%+v", stored)
			}
			if _, ok := stored[0]["compact_assistant_message_threshold"]; ok {
				t.Fatal("disabled threshold was not deleted from the configuration file")
			}
		}
	}
}
