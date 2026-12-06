package debugpanel

import (
	"fmt"
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"

	"github.com/justwasm/pigasus/internal/core/wirelog"
	"github.com/justwasm/pigasus/internal/ui/tuilib"
)

// TestPromptNamesTheProjection pins the visible name while preserving old routes.
func TestPromptNamesTheProjection(t *testing.T) {
	for _, name := range []string{"prompt", "wire", "payload", "next"} {
		view, ok := ViewByName(name)
		if !ok || view != ViewWire {
			t.Fatalf("%q resolved to %v, %v", name, view, ok)
		}
	}
	p := New(Seams{Width: func() int { return 140 }, Height: func() int { return 30 }})
	p.SetView(ViewWire)
	frame := strings.Join(p.Lines(), "\n")
	for _, want := range []string{tuilib.TabBarActiveOpen + "Prompt", "current host prompt projection", "not the actual HTTP request", "Requests: captured HTTP"} {
		if !strings.Contains(frame, want) {
			t.Errorf("frame missing %q:\n%s", want, frame)
		}
	}
	if strings.Contains(ansi.Strip(frame), "Wire request") {
		t.Fatal("projection still claims to be a wire request")
	}
}

// TestPromptToolReaderDefaultsToPrettyJSON exercises a tool's host-loaded
// description, schema and declaration through Enter and the pretty/raw toggle.
func TestPromptToolReaderDefaultsToPrettyJSON(t *testing.T) {
	const schema = `{"type":"object","properties":{"path":{"type":"string"}}}`
	const declaration = `[{"name":"read_file","parameters":{"type":"object"}}]`
	const description = "Read the requested file."
	s := &readSeam{body: Body{Parts: []ReaderPart{
		{Label: "description", Text: description},
		{Label: "schema", Text: schema},
		{Label: "wire", Text: declaration},
	}}}
	p := New(Seams{
		Width: func() int { return 140 }, Height: func() int { return 60 },
		Wire: func() WireState {
			return WireState{Tools: []WireTool{{Name: "read_file", Bytes: len(declaration)}}}
		},
		Read: s.read,
	})
	p.SetView(ViewWire)
	p.Lines()
	for i, row := range p.wire.flattened() {
		if row.ID == "wire/tools/read_file" {
			p.wire.cursor = i
			break
		}
	}
	_, cmd := p.HandleKey(tea.Key{Code: tea.KeyEnter})
	if !runRead(t, p, cmd) || len(s.asked) != 1 || s.asked[0] != "wire/tools/read_file" {
		t.Fatalf("Enter did not open the tool declaration: %v", s.asked)
	}
	frame := strings.Join(p.Lines(), "\n")
	if !strings.Contains(frame, tuilib.TabBarActiveOpen+"Prompt") {
		t.Fatalf("tool reader left the Prompt tab:\n%s", frame)
	}
	pretty := ansi.Strip(frame)
	for _, want := range []string{description, `"type": "object",`, `"path": {`, `"name": "read_file",`, "·  json"} {
		if !strings.Contains(pretty, want) {
			t.Errorf("pretty tool reader missing %q:\n%s", want, pretty)
		}
	}
	if strings.Contains(pretty, schema) || strings.Contains(pretty, declaration) {
		t.Fatalf("tool JSON remains compact:\n%s", pretty)
	}
	p.HandleKey(tea.Key{Code: 'p', Text: "p"})
	raw := ansi.Strip(strings.Join(p.Lines(), "\n"))
	for _, want := range []string{description, schema, declaration} {
		if !strings.Contains(raw, want) {
			t.Errorf("raw tool reader missing %q:\n%s", want, raw)
		}
	}
	p.HandleKey(tea.Key{Code: 'p', Text: "p"})
	if got := ansi.Strip(strings.Join(p.Lines(), "\n")); got != pretty {
		t.Fatalf("pretty toggle did not restore the tool reader:\n%s", got)
	}
}

// TestRequestReaderKeepsItsTabAndPrettyToggle checks the frame through Enter,
// pretty/raw presentation, format cycling and the return to the request list.
func TestRequestReaderKeepsItsTabAndPrettyToggle(t *testing.T) {
	const raw = `{"model":"sample","input":{"text":"hello"}}`
	p := New(Seams{
		Width: func() int { return 140 }, Height: func() int { return 60 },
		Requests: func() RequestState {
			return RequestState{Records: []wirelog.Record{{Seq: 7, Method: "POST", Path: "/responses", Status: 200, RequestBody: raw}}}
		},
	})
	p.SetView(ViewRequests)
	p.Lines()
	p.HandleKey(tea.Key{Code: tea.KeyEnter})
	frame := strings.Join(p.Lines(), "\n")
	if !strings.Contains(frame, tuilib.TabBarActiveOpen+"Requests") || strings.Contains(frame, tuilib.TabBarActiveOpen+"Summary") {
		t.Fatalf("Enter changed the rendered active tab:\n%s", frame)
	}
	for _, want := range []string{"request body", `"model": "sample",`, "p pretty", "y copies displayed text", "c/C export stored exchange"} {
		if !strings.Contains(ansi.Strip(frame), want) {
			t.Errorf("reader missing %q:\n%s", want, frame)
		}
	}
	for _, key := range []tea.Key{{Code: tea.KeyEnter}, {Code: 'x', Text: "x"}} {
		if handled, _ := p.HandleKey(key); !handled {
			t.Fatalf("reader leaked %v to its host", key)
		}
		if got := strings.Join(p.Lines(), "\n"); got != frame {
			t.Fatalf("unbound reader key changed frame:\n%s", got)
		}
	}
	pretty := ansi.Strip(frame)
	if strings.Contains(pretty, raw) || !strings.Contains(pretty, "·  json") {
		t.Fatalf("request reader did not default to disclosed indented JSON:\n%s", pretty)
	}
	p.HandleKey(tea.Key{Code: 'p', Text: "p"})
	if got := ansi.Strip(strings.Join(p.Lines(), "\n")); !strings.Contains(got, raw) {
		t.Fatalf("raw toggle did not restore source:\n%s", got)
	}
	p.HandleKey(tea.Key{Code: 'p', Text: "p"})
	if got := ansi.Strip(strings.Join(p.Lines(), "\n")); !strings.Contains(got, `"model": "sample",`) || strings.Contains(got, raw) {
		t.Fatalf("pretty toggle did not indent source:\n%s", got)
	}
	p.HandleKey(tea.Key{Code: 'p', Text: "p"})
	for i := 0; i < 2; i++ {
		p.HandleKey(tea.Key{Code: 't', Text: "t"})
	}
	if got := ansi.Strip(strings.Join(p.Lines(), "\n")); !strings.Contains(got, "model: sample") {
		t.Fatalf("existing YAML cycle lost:\n%s", got)
	}
	p.HandleKey(tea.Key{Code: tea.KeyEscape})
	frame = strings.Join(p.Lines(), "\n")
	if !strings.Contains(frame, tuilib.TabBarActiveOpen+"Requests") || !strings.Contains(ansi.Strip(frame), "/responses") || strings.Contains(ansi.Strip(frame), "request body") {
		t.Fatalf("Esc did not return to Requests list:\n%s", frame)
	}
}

// TestPrettyHintFitsANarrowReader makes the option discoverable before paging.
func TestPrettyHintFitsANarrowReader(t *testing.T) {
	hint := ansi.Strip(legendRow(ReaderLegendFor(true, true), 60))
	for _, want := range []string{"esc close", "p pretty"} {
		if !strings.Contains(hint, want) {
			t.Errorf("narrow hint missing %q: %s", want, hint)
		}
	}
}

// TestRequestEnterKeyPressShapes pins the key conversion used by the host
// for terminals that send Enter with or without carriage-return text.
func TestRequestEnterKeyPressShapes(t *testing.T) {
	for _, text := range []string{"", "\r"} {
		t.Run(fmt.Sprintf("text=%q", text), func(t *testing.T) {
			p := New(Seams{Width: func() int { return 140 }, Height: func() int { return 40 }, Requests: func() RequestState { return reqFixture() }})
			p.SetView(ViewRequests)
			p.Lines()
			msg := tea.KeyPressMsg(tea.Key{Code: tea.KeyEnter, Text: text})
			for i := 0; i < 2; i++ {
				if handled, _ := p.HandleKey(msg.Key()); !handled {
					t.Fatal("Enter event not consumed")
				}
				frame := strings.Join(p.Lines(), "\n")
				if !strings.Contains(frame, tuilib.TabBarActiveOpen+"Requests") || !strings.Contains(ansi.Strip(frame), "request headers") {
					t.Fatalf("Enter left Requests reader:\n%s", frame)
				}
			}
		})
	}
}
