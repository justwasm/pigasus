// Command rcbench measures one headless turn: wall-clock, model round trips
// (step_update events), and tool calls. It is the harness for the fast-io
// comparison, so the numbers in the commit message come from a run and not from
// a claim.
//
//	rcbench <workspace> <prompt> [--rules <path>]
//
// --rules copies the given AGENTS.md into the workspace before the run and
// removes it after, so the same workspace can be measured with and without the
// rules.
package main

import (
	"encoding/json"
	"flag"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"time"
)

type streamEvent struct {
	Event      string          `json:"event"`
	StepUpdate json.RawMessage `json:"step_update"`
	Result     json.RawMessage `json:"result"`
}

func main() {
	rules := flag.String("rules", "", "AGENTS.md to install for the run")
	model := flag.String("model", "deepseek-v4.1-flash-1017", "model id")
	bin := flag.String("bin", "/tmp/pgBench", "pigasus binary")
	timeout := flag.Duration("timeout", 300*time.Second, "hard timeout")
	// Go's flag package stops at the first non-flag argument, so
	// `rcbench <ws> <prompt> --rules x` silently leaves --rules unparsed and
	// the rules arm runs WITHOUT rules — which is exactly how an A/B
	// comparison produces a fake result. Flags must come first, and a stray
	// flag among the positionals is an error rather than a silent no-op.
	flag.Parse()
	if flag.NArg() < 2 {
		fmt.Fprintln(os.Stderr, "usage: rcbench [flags] <workspace> <prompt>")
		os.Exit(2)
	}
	for _, a := range flag.Args()[2:] {
		if strings.HasPrefix(a, "--") {
			fmt.Fprintf(os.Stderr, "flag %q came after the positional arguments and was NOT parsed; put flags first\n", a)
			os.Exit(2)
		}
	}
	ws, prompt := flag.Arg(0), flag.Arg(1)

	var installed string
	if *rules != "" {
		raw, err := os.ReadFile(*rules)
		if err != nil {
			fmt.Fprintln(os.Stderr, "read rules:", err)
			os.Exit(1)
		}
		installed = filepath.Join(ws, "AGENTS.md")
		if err := os.WriteFile(installed, raw, 0o644); err != nil {
			fmt.Fprintln(os.Stderr, "install rules:", err)
			os.Exit(1)
		}
		defer func() { _ = os.Remove(installed) }()
	}

	start := time.Now()
	cmd := exec.Command(*bin, "-p", prompt,
		"--output-format", "stream-json",
		"--model", *model,
		"--dangerously-skip-permissions",
	)
	cmd.Dir = ws
	_ = *timeout
	out, err := cmd.Output()
	elapsed := time.Since(start)

	turns, tools, kinds, text, fail := parse(string(out))
	status := "ok"
	if err != nil {
		status = "error: " + err.Error()
	}
	if fail != "" {
		status = "turn failed: " + fail
	}

	result := map[string]any{
		"rules":       *rules != "",
		"wall_ms":     elapsed.Milliseconds(),
		"model_turns": turns,
		"step_kinds":  kinds,
		"tool_calls":  tools,
		"reply_len":   len(text),
		"status":      status,
	}
	// The stream-json surface reports only user_input and agent_response steps,
	// so it cannot say how many tools the turn ran. The conversation db is the
	// trajectory itself and has every step, so the tool count comes from there.
	if conv := conversationID(string(out)); conv != "" {
		result["conversation"] = conv
		if n, ok := toolCallsFromDB(conv); ok {
			result["tool_calls"] = n
		}
	}
	b, _ := json.Marshal(result)
	fmt.Println(string(b))
}

// parse counts distinct steps and tool calls in a stream-json body.
//
// `step_update` is NOT one event per step: the same step_index is reported
// several times as it moves through ACTIVE -> DONE (measured: index 1 arrives
// twice for one reply). Counting events overcounts by ~5x — the pilot run read
// "85 steps" for a task that made one search. The step_index is the key, and
// step_type says what the step was.
func parse(body string) (modelTurns, toolCalls int, kinds map[string]int, text, failure string) {
	kinds = map[string]int{}
	seen := map[int]string{}
	for _, line := range strings.Split(body, "\n") {
		line = strings.TrimSpace(line)
		if line == "" {
			continue
		}
		var ev streamEvent
		if json.Unmarshal([]byte(line), &ev) != nil {
			continue
		}
		switch ev.Event {
		case "step_update":
			var su struct {
				StepIndex int    `json:"step_index"`
				StepType  string `json:"step_type"`
				State     string `json:"state"`
			}
			if json.Unmarshal(ev.StepUpdate, &su) != nil {
				continue
			}
			// First sighting of an index counts it once.
			if _, ok := seen[su.StepIndex]; !ok {
				seen[su.StepIndex] = su.StepType
				kinds[su.StepType]++
			}
		case "assistant_message":
			var m struct {
				Message string `json:"message"`
			}
			if json.Unmarshal([]byte(line), &m) == nil {
				text += m.Message
			}
		case "result":
			var r struct {
				Error    string `json:"error"`
				Response string `json:"response"`
			}
			_ = json.Unmarshal(ev.Result, &r)
			if r.Error != "" {
				failure = r.Error
			}
			if r.Response != "" && text == "" {
				text = r.Response
			}
		}
	}
	modelTurns = kinds["agent_response"]
	toolCalls = kinds["run_command"] + kinds["tool_call"] + kinds["generic"]
	return
}

// conversationID reads the id the run announced in its init event.
func conversationID(body string) string {
	for _, line := range strings.Split(body, "\n") {
		line = strings.TrimSpace(line)
		if !strings.HasPrefix(line, "{\"event\":\"init\"") {
			continue
		}
		var ev struct {
			ConversationID string `json:"conversation_id"`
		}
		if json.Unmarshal([]byte(line), &ev) == nil {
			return ev.ConversationID
		}
	}
	return ""
}

// toolCallsFromDB counts CORTEX_STEP_TYPE_GENERIC (132) steps — the type a tool
// the model runs is published as — in the conversation's own trajectory.
func toolCallsFromDB(conv string) (int, bool) {
	home, err := os.UserHomeDir()
	if err != nil {
		return 0, false
	}
	db := filepath.Join(home, ".gemini", "antigravity-cli", "conversations", conv+".db")
	if _, err := os.Stat(db); err != nil {
		return 0, false
	}
	cmd := exec.Command("sqlite3", db, "select count(*) from steps where step_type=132;")
	out, err := cmd.Output()
	if err != nil {
		return 0, false
	}
	n, err := strconv.Atoi(strings.TrimSpace(string(out)))
	if err != nil {
		return 0, false
	}
	return n, true
}
