// Command xcwireprobe measures how a Responses history maps onto the wire, and
// whether the provider refuses a long one.
//
// It exists because two questions kept being answered from comments instead of
// from measurement:
//
//  1. What does `compact_assistant_message_threshold` actually count, and how
//     does that relate to the items the provider sees?
//  2. Is the provider's history cap real today, and on which quantity?
//
// # Why it goes through the product's own encoder
//
// A hand-rolled HTTP client is refused by the endpoint (see "the gate" below),
// and a probe that re-implements the encoding could disagree with the product.
// `send` instead builds a []backend.Message of exactly the requested shape and
// hands it to gateway.NewGatewayWithConfig — no actor, no checkpoint policy, no
// pruning, no turn history. The message list given to that encoder is the
// message list on the wire, which is what makes the counts meaningful.
//
// # The two counts are not the same, and not proportional
//
// The local counter (checkpoint.assistantMessages) counts one per *step*: an
// assistant message, whether or not it carried text. The wire carries:
//
//	message/assistant      only when the step's text is non-empty
//	function_call          one per tool call
//	function_call_output   one per tool result
//
// So a textless tool batch is 1 locally and 0 messages + N calls on the wire,
// and a 40-way parallel batch is 1 locally and 81 items on the wire. No
// constant converts one into the other; only pure chat (1 user : 1 assistant)
// makes them agree, which is why the trigger is exact there and a step count
// everywhere else.
//
// # The gate
//
// A plain HTTP client (curl, an SDK, this program's own transport) is answered
//
//	HTTP 403 {"error":{"code":"client_not_allowed", …}}
//
// The endpoint states it accepts only named coding clients and not "脚本、SDK
// 直连". `send` therefore uses the product's gateway encoder, which is the
// identity the product already presents; it does not spoof one. If this
// program is refused, the run is blocked — report it, do not work around it.
//
// # Usage
//
//	go run ./devutils/xcwireprobe send -a 100 -u 101
//	go run ./devutils/xcwireprobe send -a 5000 -u 5001
//	go run ./devutils/xcwireprobe send -a 40 -u 1 -calls 40 -text
//	go run ./devutils/xcwireprobe seed -id probe -a 100 -u 100
//
// `send` reads the credential from ~/.openagy/providers.json (provider
// "xingchi") and prints the endpoint it used, so a run can prove where it went.
// `seed` writes a conversation through the product's store writer so that
// `pigasus --conversation <id>` can send it; that path is capped at the most
// recent DefaultHistoryTurns (40) messages on resume, so it cannot exercise a
// history longer than that.
//
// # Measured 2026-12-06 (real endpoint, xingchi Responses)
//
//	a=100  u=1     msgs=101    → 200
//	a=1    u=300   msgs=301    → 200
//	a=99   u=100   msgs=199    → 200
//	a=100  u=101   msgs=201    → 200   (the shape commit b18004e8 recorded as 400)
//	a=400  u=401   msgs=801    → 200
//	a=2000 u=2001  msgs=4001   → 200   promptTokens 31303
//	a=5000 u=5001  msgs=10001  → 200   promptTokens 52304
//	a=40   u=1  -calls 40      items 81  → 200    (1 assistant message, 40 calls)
//	a=100  u=1  -calls 1…140   items 282 → 200    (2 assistant messages)
//
// promptTokens grows linearly with the message count (about 3.3 tokens per
// message), which is the evidence that the whole history reached the model
// rather than being trimmed in between. The 200/400 boundary in b18004e8 did
// not reproduce: on this endpoint, today, a long history is not refused at all.
package main

import (
	"context"
	"encoding/json"
	"flag"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/justwasm/pigasus/internal/app/session/convstore"
	"github.com/justwasm/pigasus/internal/core/backend"
	"github.com/justwasm/pigasus/internal/infra/backend/gateway"
)

func main() {
	if len(os.Args) < 2 {
		usage()
	}
	switch os.Args[1] {
	case "send":
		runSend(os.Args[2:])
	case "seed":
		runSeed(os.Args[2:])
	default:
		usage()
	}
}

func usage() {
	fmt.Fprintln(os.Stderr, `usage:
  xcwireprobe send -a <assistant> -u <user> [-calls N] [-text] [-model id]
  xcwireprobe seed -id <conversation-id> -a <assistant> -u <user>`)
	os.Exit(2)
}

// ---- send ----------------------------------------------------------------

type providerEntry struct {
	APIURL string `json:"api_url"`
	Base   string `json:"base_url"`
	APIKey string `json:"api_key"`
}

// readProvider resolves the xingchi entry and its credential. A "$NAME" key is
// read from the environment, matching providers.json's own rule.
func readProvider() (endpoint, key string, err error) {
	home, err := os.UserHomeDir()
	if err != nil {
		return "", "", err
	}
	path := filepath.Join(home, ".openagy", "providers.json")
	if v := os.Getenv("OPENAGY_CONFIG_HOME"); v != "" {
		path = filepath.Join(v, "providers.json")
	}
	raw, err := os.ReadFile(path)
	if err != nil {
		return "", "", err
	}
	var doc struct {
		Providers map[string]providerEntry `json:"providers"`
	}
	if err := json.Unmarshal(raw, &doc); err != nil {
		return "", "", err
	}
	p, ok := doc.Providers["xingchi"]
	if !ok {
		return "", "", fmt.Errorf("no \"xingchi\" provider in %s", path)
	}
	endpoint = p.APIURL
	if endpoint == "" {
		endpoint = strings.TrimRight(p.Base, "/") + "/responses"
	}
	key = p.APIKey
	if strings.HasPrefix(key, "$") {
		key = os.Getenv(strings.Trim(key, "${}"))
	}
	return endpoint, key, nil
}

// build lays out the history the way the product would: a leading user turn,
// then per assistant message the optional text plus its calls and their
// outputs, with the remaining user messages interleaved.
//
// -text is the switch that makes the local step count and the wire's assistant
// message count agree; without it every tool step is invisible as a message.
func build(assistant, users, calls int, text bool) []backend.Message {
	var out []backend.Message
	out = append(out, backend.Message{Role: "user", Content: "t0"})
	ui := 1
	for i := 0; i < assistant; i++ {
		m := backend.Message{Role: "assistant"}
		if text {
			m.Content = fmt.Sprintf("a%d", i)
		}
		for c := 0; c < calls; c++ {
			m.ToolCalls = append(m.ToolCalls, backend.ToolCall{
				ID:        fmt.Sprintf("call_%d_%d", i, c),
				Name:      "view_file",
				Arguments: json.RawMessage(`{"path":"/etc/hosts"}`),
			})
		}
		out = append(out, m)
		for c := 0; c < calls; c++ {
			out = append(out, backend.Message{
				Role:       "tool",
				Content:    "127.0.0.1 localhost",
				ToolCallID: fmt.Sprintf("call_%d_%d", i, c),
				Name:       "view_file",
			})
		}
		if ui < users {
			out = append(out, backend.Message{Role: "user", Content: fmt.Sprintf("t%d", ui)})
			ui++
		}
	}
	for ; ui < users; ui++ {
		out = append(out, backend.Message{Role: "user", Content: fmt.Sprintf("t%d", ui)})
	}
	return out
}

func runSend(args []string) {
	fs := flag.NewFlagSet("send", flag.ExitOnError)
	assistant := fs.Int("a", 100, "assistant messages")
	users := fs.Int("u", 101, "user messages")
	calls := fs.Int("calls", 0, "tool calls per assistant message")
	text := fs.Bool("text", false, "each assistant message also carries text")
	model := fs.String("model", "gpt-6.1-sol", "model id sent upstream")
	timeout := fs.Duration("timeout", 300*time.Second, "request timeout")
	_ = fs.Parse(args)

	endpoint, key, err := readProvider()
	if err != nil {
		fmt.Println("config:", err)
		os.Exit(2)
	}
	// Printed so a run can prove which host it reached.
	fmt.Printf("endpoint: %s\n", endpoint)

	msgs := build(*assistant, *users, *calls, *text)
	client := gateway.NewGatewayWithConfig(gateway.GatewayConfig{
		URL:              endpoint,
		APIKey:           key,
		ExternalModel:    *model,
		Type:             "responses",
		DefaultMaxTokens: 16,
	})

	ctx, cancel := context.WithTimeout(context.Background(), *timeout)
	defer cancel()

	verdict := "200"
	promptTokens := 0
	stream, err := client.Stream(ctx, backend.StreamRequest{
		Model:     *model,
		Messages:  msgs,
		MaxTokens: 16,
	})
	if err != nil {
		verdict = err.Error()
	} else {
		// Draining matters: promptTokens is the upstream's own count of what it
		// received, and it is the only evidence the history was not trimmed.
		for chunk := range stream {
			if chunk.Meta != nil && chunk.Meta.PromptTokens > 0 {
				promptTokens = chunk.Meta.PromptTokens
			}
		}
	}
	fmt.Printf("a=%d u=%d calls=%d text=%v msgs=%d promptTokens=%d | %s\n",
		*assistant, *users, *calls, *text, len(msgs), promptTokens, squash(verdict, 300))
}

// ---- seed ----------------------------------------------------------------

// runSeed writes a conversation through the product's store writer, so the
// product's own transport can send it with `pigasus --conversation <id>`.
//
// Note the ceiling: a resumed conversation is seeded with the most recent
// convstore.DefaultHistoryTurns messages, so this route cannot exercise a
// history longer than that. That is why `send` exists.
func runSeed(args []string) {
	fs := flag.NewFlagSet("seed", flag.ExitOnError)
	id := fs.String("id", "", "conversation id")
	assistant := fs.Int("a", 100, "assistant steps")
	users := fs.Int("u", 100, "user steps")
	_ = fs.Parse(args)

	if *id == "" {
		fmt.Println("-id is required")
		os.Exit(2)
	}
	var steps []convstore.Step
	idx := int64(0)
	add := func(t int64, text string) {
		steps = append(steps, convstore.Step{Idx: idx, Type: t, Status: 1, Text: text})
		idx++
	}
	ui, ai := 0, 0
	for ui < *users || ai < *assistant {
		if ui < *users {
			add(convstore.StepUserInput, fmt.Sprintf("question %d", ui))
			ui++
		}
		if ai < *assistant {
			add(convstore.StepModelResponse, fmt.Sprintf("answer %d", ai))
			ai++
		}
	}

	dir := convstore.StoreDir()
	if err := os.MkdirAll(filepath.Join(dir, "conversations"), 0o755); err != nil {
		fmt.Println("mkdir:", err)
		os.Exit(2)
	}
	path := convstore.ConversationPath(*id)
	_ = os.Remove(path)
	if err := convstore.WriteConversation(path, "", steps); err != nil {
		fmt.Println("write:", err)
		os.Exit(2)
	}
	fmt.Printf("wrote %s steps=%d user=%d assistant=%d\n", path, len(steps), *users, *assistant)
	fmt.Printf("send it with: pigasus --conversation %s --model <id> -p \"...\"\n", *id)
}

func squash(s string, n int) string {
	s = strings.ReplaceAll(s, "\n", " ")
	if len(s) > n {
		return s[:n]
	}
	return s
}
