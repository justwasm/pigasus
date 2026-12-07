package tui

import (
	"bytes"
	"context"
	"encoding/base64"
	"fmt"
	"io"
	"strings"
	"sync"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"
)

const embeddedCopyCheckpoint = "\x1b]999;embedded-copy-checkpoint\x07"

// embeddedCopyOutput captures terminal writes and acknowledges ordered checkpoints.
type embeddedCopyOutput struct {
	mu          sync.Mutex
	buf         bytes.Buffer
	checkpoints chan struct{}
	observed    int
}

// Write acknowledges checkpoints only after preceding clipboard commands reach output.
func (o *embeddedCopyOutput) Write(data []byte) (int, error) {
	o.mu.Lock()
	defer o.mu.Unlock()
	n, err := o.buf.Write(data)
	count := bytes.Count(o.buf.Bytes(), []byte(embeddedCopyCheckpoint))
	for o.observed < count {
		o.observed++
		o.checkpoints <- struct{}{}
	}
	return n, err
}

// String returns a synchronized terminal-output snapshot.
func (o *embeddedCopyOutput) String() string {
	o.mu.Lock()
	defer o.mu.Unlock()
	return o.buf.String()
}

// embeddedCopySnapshot captures UI-owned data without racing the running program.
type embeddedCopySnapshot struct {
	frame   string
	writes  []string
	promptY int
}

// embeddedCopyProgram observes the actual host without replacing its input handling.
type embeddedCopyProgram struct {
	tea.Model
	root      *RootModel
	writes    *[]string
	snapshots chan embeddedCopySnapshot
	started   bool
}

// snapshot captures the real rendered frame and the isolated clipboard recorder.
func (m *embeddedCopyProgram) snapshot(view tea.View) {
	m.snapshots <- embeddedCopySnapshot{
		frame: view.Content, writes: append([]string(nil), (*m.writes)...),
		promptY: m.root.prompt.promptScreenY,
	}
}

// Update delegates decoded input unchanged, then orders a wire checkpoint after commands.
func (m *embeddedCopyProgram) Update(msg tea.Msg) (tea.Model, tea.Cmd) {
	var cmd tea.Cmd
	m.Model, cmd = m.Model.Update(msg)
	switch msg.(type) {
	case tea.MouseReleaseMsg, tea.KeyPressMsg, tea.KeyReleaseMsg:
		m.snapshot(m.Model.View())
		cmd = tea.Sequence(cmd, tea.Raw(embeddedCopyCheckpoint))
	}
	return m, cmd
}

// View publishes startup geometry only after the actual host has rendered its root.
func (m *embeddedCopyProgram) View() tea.View {
	view := m.Model.View()
	if !m.started {
		m.started = true
		m.snapshot(view)
	}
	return view
}

// TestEmbeddedWorkbenchCopyProgram exercises the real root and renderer with terminal bytes.
func TestEmbeddedWorkbenchCopyProgram(t *testing.T) {
	for _, tc := range []struct {
		name, text, want string
		endX             int
		key              string
		highlight        bool
	}{
		{"ctrl copy", "hello world", "hello", 7, "\x03", true},
		{"CSI-u ctrl copy", "hello world", "hello", 7, "\x1b[99;5u", true},
		{"CSI-u ctrl associated text", "hello world", "hello", 7, "\x1b[99;5;99u", true},
		{"release without press", "hello world", "", 7, "\x1b[99;5:3u", true},
		{"selection without key", "hello world", "", 7, "", true},
		{"empty selection", "hello world", "", 2, "\x1b[99;5u", false},
		{"empty composer", "", "", 7, "\x1b[99;5u", false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			host, root := workbenchCopyModel(t, tc.text)
			writes := recordClipboard(t)
			ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
			defer cancel()
			output := &embeddedCopyOutput{checkpoints: make(chan struct{}, 2)}
			model := &embeddedCopyProgram{
				Model: host, root: root, writes: writes,
				snapshots: make(chan embeddedCopySnapshot, 3),
			}
			input, writer := io.Pipe()
			stopClosing := context.AfterFunc(ctx, func() {
				_ = input.CloseWithError(ctx.Err())
				_ = writer.CloseWithError(ctx.Err())
			})
			defer stopClosing()
			program := tea.NewProgram(model,
				tea.WithContext(ctx), tea.WithInput(input), tea.WithOutput(output),
				tea.WithWindowSize(100, 30),
				tea.WithEnvironment([]string{"TERM=xterm-256color"}),
				tea.WithoutSignalHandler(),
			)
			var runErr error
			done := make(chan struct{})
			go func() {
				_, runErr = program.Run()
				close(done)
			}()
			defer func() {
				cancel()
				_ = writer.Close()
				_ = input.Close()
				<-done
			}()

			await := func(ready <-chan struct{}) {
				t.Helper()
				select {
				case <-ready:
				case <-done:
					t.Fatalf("program exited before checkpoint: %v; output: %q", runErr, output.String())
				case <-ctx.Done():
					t.Fatalf("checkpoint deadline: %v; output: %q", ctx.Err(), output.String())
				}
			}
			snapshot := func() embeddedCopySnapshot {
				t.Helper()
				select {
				case frame := <-model.snapshots:
					return frame
				case <-ctx.Done():
					t.Fatalf("render deadline: %v; output: %q", ctx.Err(), output.String())
					return embeddedCopySnapshot{}
				}
			}
			initial := snapshot()
			// SGR coordinates are one-based; add the workbench's one chrome row.
			y := initial.promptY + 2
			mouse := fmt.Sprintf("\x1b[<0;3;%dM\x1b[<32;%d;%dM\x1b[<0;%d;%dm", y, tc.endX+1, y, tc.endX+1, y)
			if _, err := io.WriteString(writer, mouse); err != nil {
				t.Fatalf("write SGR selection: %v", err)
			}
			await(output.checkpoints)
			selected := snapshot()
			if len(selected.writes) != 0 || strings.Contains(output.String(), "\x1b]52;") {
				t.Fatalf("mouse selection copied before key: writes=%q output=%q", selected.writes, output.String())
			}
			if got := strings.Contains(selected.frame, "\x1b[7mhello"); got != tc.highlight {
				t.Fatalf("rendered hello highlight = %v, want %v; frame: %q", got, tc.highlight, selected.frame)
			}

			if tc.key != "" {
				if _, err := io.WriteString(writer, tc.key); err != nil {
					t.Fatalf("write copy key: %v", err)
				}
				await(output.checkpoints)
				selected = snapshot()
			}
			program.Quit()
			select {
			case <-done:
				if runErr != nil {
					t.Fatalf("Program.Run: %v; output: %q", runErr, output.String())
				}
			case <-ctx.Done():
				t.Fatalf("program exit deadline: %v", ctx.Err())
			}
			wantCount := 0
			if tc.want != "" {
				wantCount = 1
				osc52 := "\x1b]52;c;" + base64.StdEncoding.EncodeToString([]byte(tc.want)) + "\x07"
				if !strings.Contains(output.String(), osc52) {
					t.Errorf("missing actual OSC52 write %q; output: %q", osc52, output.String())
				}
			}
			if len(selected.writes) != wantCount || wantCount == 1 && selected.writes[0] != tc.want {
				t.Errorf("clipboard writes = %q, want %d writes of %q", selected.writes, wantCount, tc.want)
			}
			if got := strings.Count(output.String(), "\x1b]52;"); got != wantCount {
				t.Errorf("OSC52 writes = %d, want %d; output: %q", got, wantCount, output.String())
			}
			if got := strings.Contains(selected.frame, "Copied 5 characters"); got != (wantCount == 1) {
				t.Errorf("rendered copy notice = %v, want %v; frame: %q", got, wantCount == 1, selected.frame)
			}
			if got := root.prompt.input.Value(); got != tc.text {
				t.Errorf("copy edited composer to %q, want %q", got, tc.text)
			}
		})
	}
}
