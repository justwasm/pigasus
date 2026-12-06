package validate_test

import (
	"strings"
	"testing"
	"testing/fstest"

	"github.com/justwasm/pigasus/internal/features/plugins/validate"
)

// serverOfLength builds a server name of n letters, so the tool-name prefix is
// `mcp_<plugin>_<server>_` of a known length:
// len("mcp_") + len(plugin) + 1 + n + 1.
func serverOfLength(n int) string { return strings.Repeat("s", n) }

// prefixPlugin is the 20-character plugin name the band test spans under.
const prefixPlugin = "pppppppppppppppppppp"

// prefixFixture builds a native plugin whose only MCP server is named
// serverName, which is all the prefix check reads.
func prefixFixture(pluginName, serverName string) fstest.MapFS {
	return fstest.MapFS{
		"plugin.json":     file(`{"name":"` + pluginName + `","version":"1.0.0","logo":"assets/logo.svg"}`),
		"assets/logo.svg": file("<svg/>"),
		"mcp_config.json": file(`{"mcpServers":{"` + serverName + `":{"command":"true"}}}`),
	}
}

// specFixture builds an Agent Plugins plugin with the given mcp.json.
func specFixture(mcpJSON string) fstest.MapFS {
	return fstest.MapFS{
		"plugin.json":     file(`{"$schema":"https://agent-plugins.org/schemas/1.0.0/plugin.schema.json","name":"specplug","version":"1.0.0","logo":"assets/logo.svg"}`),
		"assets/logo.svg": file("<svg/>"),
		"mcp.json":        file(mcpJSON),
	}
}

// prefixFindings returns the prefix findings of a report, so a test can count
// them as well as read them.
func prefixFindings(report validate.Report) []validate.Finding {
	var out []validate.Finding
	for _, f := range report.Findings {
		if strings.Contains(f.Message, "none of its tools will load") ||
			strings.Contains(f.Message, "tools with names longer") {
			out = append(out, f)
		}
	}
	return out
}

// TestMCPPrefixWarnBandMatchesTheReference pins the band the reference warns
// in: a 32-character prefix is silent, 33 through 63 warn, 64 and over are
// errors. Measured 2026-12-05 against agy 1.5.25 by spanning the server length
// from 1 to 40 with a 20-character plugin name.
func TestMCPPrefixWarnBandMatchesTheReference(t *testing.T) {
	cases := []struct {
		prefixLen int
		want      validate.Severity // "" means no finding
	}{
		{prefixLen: 27, want: ""},
		{prefixLen: 32, want: ""},
		{prefixLen: 33, want: validate.SeverityWarning},
		{prefixLen: 52, want: validate.SeverityWarning},
		{prefixLen: 63, want: validate.SeverityWarning},
		{prefixLen: 64, want: validate.SeverityError},
		{prefixLen: 69, want: validate.SeverityError},
		{prefixLen: 89, want: validate.SeverityError},
	}
	for _, tc := range cases {
		serverLen := tc.prefixLen - (len("mcp_") + len(prefixPlugin) + 2)
		got := check(t, prefixFixture(prefixPlugin, serverOfLength(serverLen)), "plugin.json")
		found := prefixFindings(got.Report)
		switch tc.want {
		case "":
			if len(found) != 0 {
				t.Errorf("prefix %d: want no prefix finding, got %+v", tc.prefixLen, found)
			}
		default:
			if len(found) != 1 || found[0].Severity != tc.want {
				t.Errorf("prefix %d: want one %q finding, got %+v", tc.prefixLen, tc.want, found)
			}
		}
	}
}

// TestMCPPrefixErrorAndWarningWording pins the reference's exact sentences.
func TestMCPPrefixErrorAndWarningWording(t *testing.T) {
	t.Run("error over the limit", func(t *testing.T) {
		long := strings.Repeat("p", 60)
		got := check(t, prefixFixture(long, "a-very-long-server-name"), "plugin.json")
		want := `server "a-very-long-server-name": none of its tools will load: their names start with "mcp_` +
			long + `_a-very-long-server-name_" (89 characters), and a tool name can have at most 64. Shorten the plugin or server name`
		requireFinding(t, got.Report, validate.SeverityError, "mcp_config.json", want)
	})

	t.Run("warning with room left", func(t *testing.T) {
		got := check(t, prefixFixture(prefixPlugin, serverOfLength(7)), "plugin.json")
		want := `server "sssssss": tools with names longer than 31 characters won't load: their names start with "mcp_` +
			prefixPlugin + `_sssssss_" (33 characters), and a tool name can have at most 64. Shorten the plugin or server name`
		requireFinding(t, got.Report, validate.SeverityWarning, "mcp_config.json", want)
	})

	t.Run("one character of room is singular", func(t *testing.T) {
		// A 63-character prefix leaves room for a one-character tool name.
		got := check(t, prefixFixture(prefixPlugin, serverOfLength(37)), "plugin.json")
		requireFinding(t, got.Report, validate.SeverityWarning, "mcp_config.json", "longer than 1 character won't load")
	})
}

// TestMCPPrefixCharacterSetWinsOverLength pins the precedence: the
// character-set failure is reported alone, and without a character count.
func TestMCPPrefixCharacterSetWinsOverLength(t *testing.T) {
	got := check(t, prefixFixture("badchars", "my server/é"), "plugin.json")
	want := `server "my server/é": none of its tools will load: their names start with "mcp_badchars_my server/é_", and a tool name can hold only letters, digits, _ and -. Rename the server`
	requireFinding(t, got.Report, validate.SeverityError, "mcp_config.json", want)
	if found := prefixFindings(got.Report); len(found) != 1 {
		t.Errorf("want exactly one prefix failure, got %+v", found)
	}
}

// TestMCPPrefixSanitizesOnlyThePluginName pins the asymmetry the reference
// shows: a plugin name's illegal characters become `_`, while a server name's
// are reported as they are.
func TestMCPPrefixSanitizesOnlyThePluginName(t *testing.T) {
	cases := []struct{ name, prefix string }{
		{"a.b", "mcp_a_b_"},
		{"a_b", "mcp_a_b_"},
		{"a b", "mcp_a_b_"},
		{"a/b", "mcp_a_b_"},
		{"a+b", "mcp_a_b_"},
		{"a:b", "mcp_a_b_"},
		{"a=b", "mcp_a_b_"},
		{"a%20b", "mcp_a_20b_"},
		{"aé", "mcp_a__"},
		{"ab.", "mcp_ab__"},
		{".ab", "mcp__ab_"},
		{"a-b", "mcp_a-b_"},
		{"a--b", "mcp_a--b_"},
		{"AbC", "mcp_AbC_"},
	}
	for _, tc := range cases {
		got := check(t, prefixFixture(tc.name, "my server"), "plugin.json")
		if !finding(got.Report, validate.SeverityError, "mcp_config.json", `start with "`+tc.prefix+`my server_"`) {
			t.Errorf("plugin name %q: want prefix %q; findings: %+v", tc.name, tc.prefix, got.Report.Findings)
		}
	}
	// A plugin name that is itself kebab-case is left alone.
	got := check(t, prefixFixture("a-b", "my-server"), "plugin.json")
	if found := prefixFindings(got.Report); len(found) != 0 {
		t.Errorf("clean names should produce no prefix finding, got %+v", found)
	}
}

// TestMCPPrefixUsesTheFolderNameWhenTheManifestHasNone pins the fallback: with
// no `name`, the plugin is named after its folder.
func TestMCPPrefixUsesTheFolderNameWhenTheManifestHasNone(t *testing.T) {
	files := fstest.MapFS{
		"plugin.json":     file(`{"version":"1.0.0","logo":"assets/logo.svg"}`),
		"assets/logo.svg": file("<svg/>"),
		"mcp_config.json": file(`{"mcpServers":{"` + serverOfLength(40) + `":{"command":"true"}}}`),
	}
	got := validate.Check(validate.Source{
		Files:    files,
		Dir:      "abcdefghijabcdefghijabcdefghijabcdefghij",
		Manifest: "plugin.json",
	})
	// mcp_ + 40-character folder + _ + 40 s + _ = 86.
	requireFinding(t, got.Report, validate.SeverityError, "mcp_config.json", "(86 characters), and a tool name can have at most 64")
}

// TestMCPPrefixSkipsServersTheLoaderNeverRegisters pins that a server the
// loader drops has no prefix to check. Measured: a file with one unstartable
// server and one healthy bad-named server reports only the healthy one.
func TestMCPPrefixSkipsServersTheLoaderNeverRegisters(t *testing.T) {
	cases := map[string]string{
		"no command or url": `{"args":["a"]}`,
		"url with command":  `{"url":"http://x","command":"true"}`,
		"url with args":     `{"url":"http://x","args":["a"]}`,
		"url with env":      `{"url":"http://x","env":{"A":"1"}}`,
		"empty command":     `{"command":""}`,
		"null entry":        `null`,
		"not an object":     `"str"`,
	}
	for name, entry := range cases {
		files := fstest.MapFS{
			"plugin.json":     file(`{"name":"np","version":"1.0.0","logo":"assets/logo.svg"}`),
			"assets/logo.svg": file("<svg/>"),
			"mcp_config.json": file(`{"mcpServers":{"bad/one":` + entry + `,"bad/two":{"command":"true"}}}`),
		}
		got := check(t, files, "plugin.json")
		found := prefixFindings(got.Report)
		if len(found) != 1 || !strings.Contains(found[0].Message, `server "bad/two"`) {
			t.Errorf("%s: want the prefix finding for bad/two only, got %+v", name, found)
		}
	}

	// A server that does load keeps its prefix check, even with a url.
	files := fstest.MapFS{
		"plugin.json":     file(`{"name":"np","version":"1.0.0","logo":"assets/logo.svg"}`),
		"assets/logo.svg": file("<svg/>"),
		"mcp_config.json": file(`{"mcpServers":{"my server":{"url":"http://x"}}}`),
	}
	got := check(t, files, "plugin.json")
	requireFinding(t, got.Report, validate.SeverityError, "mcp_config.json", `server "my server": none of its tools will load`)
}

// TestMCPPrefixInsideTheAgentPluginsSpec pins the spec's own acceptance rules:
// only `stdio` with a command and `streamable-http` with a url load, so a
// server the spec skips is not prefix-checked.
func TestMCPPrefixInsideTheAgentPluginsSpec(t *testing.T) {
	loads := map[string]bool{
		`{"type":"stdio","command":"true"}`:                     true,
		`{"type":"streamable-http","url":"http://x"}`:           true,
		`{"type":"stdio","command":"true","url":"http://x"}`:    true,
		`{"type":"streamable-http","url":"http://x","args":[]}`: true,
		`{}`:                                false,
		`{"command":"true"}`:                false,
		`{"type":"sse","url":"http://x"}`:   false,
		`{"type":"other","command":"true"}`: false,
		`{"type":"STDIO","command":"true"}`: false,
		`{"type":"stdio"}`:                  false,
		`{"type":"streamable-http"}`:        false,
		`{"type":"stdio","command":"  "}`:   false,
		`"str"`:                             false,
	}
	for entry, wantLoad := range loads {
		got := check(t, specFixture(`{"mcpServers":{"bad/one":`+entry+`,"bad/two":{"type":"stdio","command":"true"}}}`), "plugin.json")
		if !got.Report.AgentPluginsSpec {
			t.Fatalf("%s: not read as an Agent Plugins plugin", entry)
		}
		var names []string
		for _, f := range prefixFindings(got.Report) {
			names = append(names, f.Message)
		}
		checkedBadOne := false
		for _, msg := range names {
			if strings.Contains(msg, `server "bad/one"`) {
				checkedBadOne = true
			}
		}
		if checkedBadOne != wantLoad {
			t.Errorf("spec entry %s: want bad/one checked=%v, got findings %+v", entry, wantLoad, names)
		}
	}
}

// TestMCPPrefixIgnoresTheFileTheSpecDoesNotRead pins that a spec plugin's
// mcp_config.json is not prefix-checked, because the flag makes mcp.json the
// source.
func TestMCPPrefixIgnoresTheFileTheSpecDoesNotRead(t *testing.T) {
	files := specFixture(`{"mcpServers":{"good":{"type":"stdio","command":"true"}}}`)
	files["mcp_config.json"] = file(`{"mcpServers":{"` + serverOfLength(60) + `":{"command":"true"}}}`)
	got := check(t, files, "plugin.json")
	for _, f := range prefixFindings(got.Report) {
		if f.File == "mcp_config.json" {
			t.Errorf("mcp_config.json must not be prefix-checked under the spec: %+v", f)
		}
	}
	requireFinding(t, got.Report, validate.SeverityWarning, "mcp_config.json", "enable-agent-plugins-spec")
}

// TestMCPPrefixCountsOnlyTheLoadableServers pins the count the prefix
// check already followed.
//
// 【一手】 agy 1.5.25, measured 2026-12-05: a spec plugin with one
// unstartable mcp.json server and one healthy mcp_config.json server
// reports `mcpServers: 0`. The counter reads mcp.json alone and counts only
// the servers the loader registers, so it agrees with the prefix gate.
func TestMCPPrefixCountsOnlyTheLoadableServers(t *testing.T) {
	files := specFixture(`{"mcpServers":{"b":{}}}`)
	files["mcp_config.json"] = file(`{"mcpServers":{"s":{"command":"true"}}}`)
	got := check(t, files, "plugin.json")
	if got.Report.Components.MCPServers != 0 {
		t.Errorf("server count = %d, want 0: mcp.json registers nothing and there is no fallback", got.Report.Components.MCPServers)
	}
	if found := prefixFindings(got.Report); len(found) != 0 {
		t.Errorf("no server loads, so no prefix is checked; got %+v", found)
	}
}

// TestMCPPrefixIsSilentWhenThereAreNoServers keeps the existing no-server
// reports unchanged.
func TestMCPPrefixIsSilentWhenThereAreNoServers(t *testing.T) {
	files := fstest.MapFS{
		"plugin.json":     file(`{"name":"quiet-plugin","version":"1.0.0","logo":"assets/logo.svg"}`),
		"assets/logo.svg": file("<svg/>"),
	}
	got := check(t, files, "plugin.json")
	if found := prefixFindings(got.Report); len(found) != 0 {
		t.Errorf("unexpected prefix finding without servers: %+v", found)
	}
}
