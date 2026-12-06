package validate

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io/fs"
	"sort"
	"strings"
)

// The tool-name prefix a plugin's MCP server puts in front of every tool it
// advertises: `mcp_<plugin>_<server>_`.
//
// 【一手】 agy 1.5.25 `plugin validate`, measured 2026-12-05 against
// /Users/gear/.openagy/bin/agy-1.5.17 (--version 1.5.25). The prefix is
// built from the *report's* plugin name — the manifest's `name`, or the
// folder name when the manifest has none — and the server's key in
// mcp_config.json (or mcp.json under the Agent Plugins spec):
//
//	{"name":"ppp…(60)","mcpServers":{"a-very-long-server-name":{…}}}
//	  → error  server "a-very-long-server-name": none of its tools will load:
//	           their names start with "mcp_ppp…_a-very-long-server-name_" (89
//	           characters), and a tool name can have at most 64. Shorten the
//	           plugin or server name
//
//	{"name":"ppp…(20)"} with a 7-character server
//	  → warning  server "sssssss": tools with names longer than 31 characters
//	             won't load: their names start with "mcp_ppp…_sssssss_" (33
//	             characters), and a tool name can have at most 64. Shorten the
//	             plugin or server name
//
// The warning band starts at a 33-character prefix and ends at 63; a
// 64-character prefix is the error (there is no room for a tool name at
// all), and a 32-character one is silent — both measured by spanning the
// server length from 1 to 40 with a 20-character plugin name. A tool name of
// one character still fits, so the count is singular there ("longer than 1
// character won't load").
//
// The character-set failure takes precedence over the length one, and
// reports without the count:
//
//	{"name":"badchars","mcpServers":{"my server/é":{…}}}
//	  → error  server "my server/é": none of its tools will load: their names
//	           start with "mcp_badchars_my server/é_", and a tool name can
//	           hold only letters, digits, _ and -. Rename the server
//
// Only the first failure of a server is reported: the "both at once"
// fixture (a 40-character server name holding `/` and `é`, plugin name 20)
// produced the character-set error alone.
//
// The plugin's name is sanitised before it goes into the prefix: every
// character outside letters, digits, `_` and `-` becomes `_`, so `a.b`, `a b`,
// `a/b`, `a+b` and `a:b` all prefix `mcp_a_b_`, `aé` prefixes `mcp_a__`, and
// `ab.` prefixes `mcp_ab__`. The server's name is NOT sanitised — `my.server`
// and `my server/é` reach the prefix exactly as written, which is why a server
// holding a space is an error and a plugin name holding one is not (measured
// 2026-12-05).
//
// A server the loader never registers has no prefix, so it is not checked —
// measured with `{"bad/one":{"url":…,"command":…}}` and
// `{"bad/three":{"args":[…]}}`, which produced only the loader's own
// complaints about those servers and the prefix error for the healthy
// `{"bad/two":{"command":…}}` beside them. The same holds inside the Agent
// Plugins spec: a server mcp.json skips (no `type`, an unsupported one, or a
// transport without its required field) is not prefix-checked. So this file
// mirrors the loader's acceptance rules instead of repeating the findings
// that explain a skip.
//
// Findings come out in server-name order, not file order: a file writing
// `z bad`, `a bad`, `m bad`, `B bad` reported them as B, a, m, z.
//
// The two configuration files are exclusive, not merged. While
// enable-agent-plugins-spec is on, a spec plugin's servers come from
// mcp.json; mcp_config.json is then only a fallback for when the flag is
// off, so its servers are neither counted nor prefix-checked — measured with
// a spec plugin whose mcp_config.json server had a 60-character name, which
// produced no finding.
const (
	// mcpToolNameLimit is the documented maximum length of a tool name.
	mcpToolNameLimit = 64
	// mcpPrefixWarnAt is the prefix length from which the reference warns:
	// half of the room is gone, leaving 31 characters for a tool name.
	mcpPrefixWarnAt = 33
)

// scanValidateMCPToolPrefixes checks every loadable server's tool-name prefix
// against the 64-character limit and the tool-name character set, and records
// the findings the reference records.
//
// rep.Name is the plugin name the prefix is built from; Check has set it by
// the time this runs.
//
// The gate is the file's own loadable servers, not rep.Components.MCPServers:
// the counter still falls back to mcp_config.json for a spec plugin whose
// mcp.json registered nothing, while the prefix follows the loader, which
// does not fall back.
func scanValidateMCPToolPrefixes(tree fs.FS, rep *Report) {
	if rep.Name == "" {
		return
	}
	file := "mcp_config.json"
	if rep.AgentPluginsSpec {
		file = "mcp.json"
	}
	for _, name := range loadableMCPServerNames(tree, file) {
		finding, ok := mcpPrefixFinding(rep.Name, name)
		if !ok {
			continue
		}
		finding.File = file
		rep.Findings = append(rep.Findings, finding)
	}
}

// loadableMCPServerNames returns the names of the servers the loader
// registers from one MCP configuration file, sorted the way the report sorts
// them.
//
// It is deliberately silent: the loader's reasons for skipping a server are
// diagnostics of their own, and this only answers which names exist to be
// prefixed.
func loadableMCPServerNames(tree fs.FS, file string) []string {
	raw, err := fs.ReadFile(tree, file)
	if err != nil {
		return nil
	}
	raw = bytes.TrimPrefix(raw, utf8BOM)
	var top map[string]json.RawMessage
	if err := json.Unmarshal(raw, &top); err != nil {
		return nil
	}
	// Both files wrap their servers in "mcpServers"; a bare top-level map is
	// reported by the loader as outside it, and contributes nothing.
	wrapper, ok := top["mcpServers"]
	if !ok {
		return nil
	}
	var entries map[string]json.RawMessage
	if err := json.Unmarshal(wrapper, &entries); err != nil {
		return nil
	}
	out := make([]string, 0, len(entries))
	for name, entry := range entries {
		if mcpServerLoads(file, entry) {
			out = append(out, name)
		}
	}
	sort.Strings(out)
	return out
}

// mcpServerLoads reports whether the loader registers one server entry.
//
// The native file's shape and the spec file's shape differ, and so do their
// rules, but both were measured the same way — by writing one server at a
// time and reading `components.mcpServers` beside the loadability finding:
//
//	mcp_config.json   command or url present, and not a url together with a
//	                  stdio-only field (`command`, `args`, `env`)
//	mcp.json          type "stdio" with a command, or type
//	                  "streamable-http" with a url
//
// An entry that is not a JSON object never loads in either file.
func mcpServerLoads(file string, entry json.RawMessage) bool {
	var spec struct {
		Command string            `json:"command"`
		Args    []json.RawMessage `json:"args"`
		Env     map[string]string `json:"env"`
		URL     string            `json:"url"`
		Type    string            `json:"type"`
	}
	if err := json.Unmarshal(entry, &spec); err != nil {
		return false
	}
	if file == "mcp.json" {
		switch strings.TrimSpace(spec.Type) {
		case "stdio":
			return strings.TrimSpace(spec.Command) != ""
		case "streamable-http":
			return strings.TrimSpace(spec.URL) != ""
		}
		return false
	}
	hasURL := strings.TrimSpace(spec.URL) != ""
	hasStdioField := strings.TrimSpace(spec.Command) != "" || len(spec.Args) > 0 || len(spec.Env) > 0
	if hasURL {
		return !hasStdioField
	}
	return strings.TrimSpace(spec.Command) != ""
}

// mcpPrefixFinding builds the finding for one server's tool-name prefix.
func mcpPrefixFinding(pluginName, serverName string) (Finding, bool) {
	prefix := "mcp_" + sanitizeMCPName(pluginName) + "_" + serverName + "_"
	if toolNameBadRune(prefix) != "" {
		return Finding{
			Severity: SeverityError,
			Message: fmt.Sprintf("server %q: none of its tools will load: their names start with %q, and a tool name can hold only letters, digits, _ and -. Rename the server",
				serverName, prefix),
		}, true
	}
	n := len(prefix)
	switch {
	case n >= mcpToolNameLimit:
		return Finding{
			Severity: SeverityError,
			Message: fmt.Sprintf("server %q: none of its tools will load: their names start with %q (%d characters), and a tool name can have at most %d. Shorten the plugin or server name",
				serverName, prefix, n, mcpToolNameLimit),
		}, true
	case n >= mcpPrefixWarnAt:
		return Finding{
			Severity: SeverityWarning,
			Message: fmt.Sprintf("server %q: tools with names longer than %d %s won't load: their names start with %q (%d characters), and a tool name can have at most %d. Shorten the plugin or server name",
				serverName, mcpToolNameLimit-n, plural(mcpToolNameLimit-n, "character"), prefix, n, mcpToolNameLimit),
		}, true
	}
	return Finding{}, false
}

// plural returns noun, or its "s" plural, for the count the reference prints.
func plural(n int, noun string) string {
	if n == 1 {
		return noun
	}
	return noun + "s"
}

// toolNameBadRune returns the first character of prefix that a tool name may
// not hold — the documented set is letters, digits, `_` and `-` — or "" when
// the prefix is clean.
func toolNameBadRune(prefix string) string {
	for _, r := range prefix {
		switch {
		case r >= 'a' && r <= 'z', r >= 'A' && r <= 'Z', r >= '0' && r <= '9', r == '_', r == '-':
		default:
			return string(r)
		}
	}
	return ""
}

// sanitizeMCPName maps every character of a plugin name that a tool name may
// not hold onto `_`, which is the one substitution the reference makes; it
// does not collapse runs or trim, so `ab.` becomes `ab_` and `a--b` is left
// alone.
func sanitizeMCPName(name string) string {
	out := make([]rune, 0, len(name))
	for _, r := range name {
		isSafe := r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z' || r >= '0' && r <= '9' || r == '_' || r == '-'
		if isSafe {
			out = append(out, r)
			continue
		}
		out = append(out, '_')
	}
	return string(out)
}
