package remotecontrol

import (
	"encoding/json"
	"os/exec"
	"strings"
	"testing"

	"github.com/justwasm/pigasus/lsproto"
)

// TestModelEffortGroupsSurviveProtoAndNativePicker exercises the real grouping
// code in the served bundle, not a second implementation of the picker rules.
func TestModelEffortGroupsSurviveProtoAndNativePicker(t *testing.T) {
	rows := []ModelInfo{
		{ID: "custom-low", Label: "Custom (Astra) (Low)", ModelID: "upstream", EffortGroup: "custom", DefaultEffort: "max"},
		{ID: "custom-max", Label: "Custom (Astra) (Max)", ModelID: "upstream", EffortGroup: "custom", DefaultEffort: "max"},
		{ID: "plain", Label: "Plain", ModelID: "plain-upstream"},
		{ID: "other-low", Label: "Custom (Astra) (Low)", ModelID: "upstream", EffortGroup: "other", DefaultEffort: "high"},
		{ID: "other-high", Label: "Custom (Astra) (High)", ModelID: "upstream", EffortGroup: "other", DefaultEffort: "high"},
	}
	data := userStatusModelConfigData(rows)
	body, err := json.Marshal(map[string]any{"userStatus": map[string]any{"cascadeModelConfigData": data}})
	if err != nil {
		t.Fatal(err)
	}
	codec, err := lsproto.New()
	if err != nil {
		t.Fatal(err)
	}
	wire, err := codec.EncodeResponse("GetUserStatus", body)
	if err != nil {
		t.Fatal(err)
	}
	decoded, err := codec.DecodeResponse("GetUserStatus", wire)
	if err != nil {
		t.Fatal(err)
	}
	var response struct {
		UserStatus struct {
			Data json.RawMessage `json:"cascadeModelConfigData"`
		} `json:"userStatus"`
	}
	if err := json.Unmarshal(decoded, &response); err != nil {
		t.Fatal(err)
	}
	node, err := exec.LookPath("node")
	if err != nil {
		t.Fatal("node required for native picker regression:", err)
	}
	script := `
const fs = require('node:fs'), vm = require('node:vm'), assert = require('node:assert/strict');
const data = JSON.parse(fs.readFileSync(0, 'utf8'));
const source = fs.readFileSync('../rcfrontend/assets/main.js', 'utf8');
// These minified helpers belong to the verbatim agy 1.5.25 bundle.
const start = source.indexOf('var Htc='), end = source.indexOf('function Ttc(', start);
assert(start >= 0 && end > start, 'native grouping code moved; update extraction');
vm.runInThisContext(source.slice(start, end));
const options = data.clientModelConfigs.map(c => ({label:c.label, modelId:c.modelId, value:c.modelOrAlias.model}));
const index = Ptc(options, data.groupedModels);
assert.equal(index.size, 2);
assert.equal(index.get('custom').size, 2);
assert.equal(index.get('other').size, 2);
assert.equal(EU(options[0], index).base, 'Custom (Astra)');
assert.equal(Rtc(index, undefined, 'custom'), 'max');
assert.equal(Rtc(index, options[0], 'custom'), 'low');
assert.equal(DU(options[2], index), undefined);
assert.equal(options[2].modelId, 'plain-upstream');
assert.equal(index.get('custom').get('max').value, options[1].value);
assert.notEqual(options[0].value, options[1].value);
console.log('native picker: distinct families, nested labels, default effort, selection and plain model passed');
`
	cmd := exec.Command(node, "-e", script)
	cmd.Stdin = strings.NewReader(string(response.UserStatus.Data))
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("native picker: %v\n%s", err, out)
	} else {
		t.Log(string(out))
	}
	configs, _ := userStatusClientModelConfigs(rows)
	for i, row := range rows {
		value, ok := modelValueFromJSON(configs[i]["modelOrAlias"].(map[string]any)["model"])
		if !ok || modelIDForWireValue(value, rows) != row.ID {
			t.Errorf("tier choice %s no longer routes to its own id", row.ID)
		}
	}
}

// TestModelEffortGroupsDoNotInventFamilies keeps single-tier and ordinary rows
// out of submenus and preserves the native upstream model id for those rows.
func TestModelEffortGroupsDoNotInventFamilies(t *testing.T) {
	rows := []ModelInfo{
		{ID: "single-high", Label: "Single (High)", ModelID: "single-upstream"},
		{ID: "plain-low", Label: "Plain Low", ModelID: "plain-upstream"},
		{ID: "plain-high", Label: "Plain High", ModelID: "plain-upstream"},
	}
	data := userStatusModelConfigData(rows)
	if _, ok := data["groupedModels"]; ok {
		t.Fatal("invented a multi-tier family")
	}
	configs := data["clientModelConfigs"].([]map[string]any)
	for i, row := range rows {
		if configs[i]["modelId"] != row.ModelID {
			t.Errorf("ordinary model id changed: %v", configs[i])
		}
	}
}
