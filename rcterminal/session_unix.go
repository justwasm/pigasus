//go:build !windows

// session_unix.go: the pty behind a terminal.
//
// 【一手】 2026-10-27, the reference's own process table: the
// language_server spawns `/opt/homebrew/bin/bash -l` — the user's
// `$SHELL`, as a *login* shell, in the terminal's directory. The
// title it reports is the shell's name ("bash").
//
// The pty itself is the same shape internal/tools builds for
// run_command (creack/pty): the child gets a new session with the
// pty slave as its controlling terminal, and the parent keeps only
// the master.
package rcterminal

import (
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"

	"github.com/creack/pty"
)

// The pty geometry the reference hands a fresh terminal. The Web UI
// resizes the terminal as soon as it is laid out, so this is only
// the starting point.
const (
	defaultRows = 24
	defaultCols = 80
)

type unixPTY struct {
	file *os.File
}

func (u *unixPTY) Read(p []byte) (int, error)  { return u.file.Read(p) }
func (u *unixPTY) Write(p []byte) (int, error) { return u.file.Write(p) }
func (u *unixPTY) Close() error                { return u.file.Close() }
func (u *unixPTY) Resize(cols, rows int) error {
	return pty.Setsize(u.file, &pty.Winsize{Rows: uint16(rows), Cols: uint16(cols)})
}

// spawn starts a shell on a fresh pty.
func spawn(dir string, extraEnv []string) (*Session, error) {
	shell := shellPath()
	termID := newTerminalID()
	ptmx, tty, err := pty.Open()
	if err != nil {
		return nil, fmt.Errorf("rcterminal: open pty: %w", err)
	}
	if err := pty.Setsize(ptmx, &pty.Winsize{Rows: defaultRows, Cols: defaultCols}); err != nil {
		_ = tty.Close()
		_ = ptmx.Close()
		return nil, fmt.Errorf("rcterminal: set pty size: %w", err)
	}
	cmd := exec.Command(shell, "-l")
	cmd.Dir = dir
	env := mergeEnv(os.Environ(), append([]string{"TERM=xterm-256color"}, extraEnv...)...)
	env = mergeEnv(env, "PIGASUS_TERMINAL_ID="+termID)
	cmd.Env = env
	cmd.Stdin, cmd.Stdout, cmd.Stderr = tty, tty, tty
	// A new session with the pty slave as the controlling terminal:
	// the same disposition creack/pty's own Start uses.
	cmd.SysProcAttr = &syscall.SysProcAttr{Setsid: true, Setctty: true, Ctty: 0}
	if err := cmd.Start(); err != nil {
		_ = tty.Close()
		_ = ptmx.Close()
		return nil, fmt.Errorf("rcterminal: start shell: %w", err)
	}
	// The parent must drop the slave: holding it open wedges the
	// child in exit() (see internal/tools/pty_unix.go).
	_ = tty.Close()

	session := newSession(termID, cmd.Process.Pid, filepath.Base(shell))
	session.cmd = cmd.Process
	session.ptmx = &unixPTY{file: ptmx}
	session.waitExit = func() int {
		if err := cmd.Wait(); err != nil {
			var exitErr *exec.ExitError
			if errors.As(err, &exitErr) {
				return exitErr.ExitCode()
			}
			return -1
		}
		return 0
	}
	return session, nil
}

// shellPath is the shell the terminal runs. The reference uses the
// user's own shell; /bin/bash is the fallback.
func shellPath() string {
	if sh := strings.TrimSpace(os.Getenv("SHELL")); sh != "" {
		return sh
	}
	return "/bin/bash"
}

// mergeEnv appends overrides onto base while replacing any earlier entry with
// the same key so child shells never see duplicate environment variables.
func mergeEnv(base []string, overrides ...string) []string {
	out := make([]string, 0, len(base)+len(overrides))
	index := make(map[string]int, len(base)+len(overrides))
	add := func(kv string) {
		eq := strings.IndexByte(kv, '=')
		if eq <= 0 {
			return
		}
		key := kv[:eq]
		if pos, ok := index[key]; ok {
			out[pos] = kv
			return
		}
		index[key] = len(out)
		out = append(out, kv)
	}
	for _, kv := range base {
		add(kv)
	}
	for _, kv := range overrides {
		add(kv)
	}
	return out
}

// pump reads the pty until the shell is gone.
func (s *Session) pump() {
	buf := make([]byte, 32*1024)
	for {
		n, err := s.ptmx.Read(buf)
		if n > 0 {
			chunk := make([]byte, n)
			copy(chunk, buf[:n])
			s.handleOutput(chunk)
		}
		if err != nil {
			break
		}
	}
	code := 0
	if s.waitExit != nil {
		code = s.waitExit()
	}
	s.finish(code)
}

// resize changes the pty's window size.
func (s *Session) resize(cols, rows int) error {
	if cols <= 0 || rows <= 0 {
		return nil
	}
	s.mu.Lock()
	if s.exited || s.closed || s.ptmx == nil {
		s.mu.Unlock()
		return ErrClosed
	}
	ptmx := s.ptmx
	s.mu.Unlock()
	return ptmx.Resize(cols, rows)
}

// close ends the terminal: the shell is signalled, the pty is
// closed, the streams are closed.
func (s *Session) close(force bool) {
	s.mu.Lock()
	if s.closed {
		s.mu.Unlock()
		return
	}
	s.closed = true
	proc := s.cmd
	ptmx := s.ptmx
	s.mu.Unlock()

	s.closeWriteQueue()

	if proc != nil {
		if force {
			_ = proc.Kill()
		} else {
			_ = proc.Signal(syscall.SIGHUP)
		}
	}
	// Closing the master hangs up the shell's session; the reader
	// goroutine then sees EOF and finishes.
	if ptmx != nil {
		_ = ptmx.Close()
	}
	s.closeSubscribers()
	close(s.done)
}
