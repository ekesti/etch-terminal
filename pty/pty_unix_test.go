//go:build darwin || dragonfly || freebsd || linux || netbsd || openbsd || solaris

package pty_test

import (
	"strings"
	"syscall"
	"testing"
	"time"

	"ekesti.dev/etch-terminal/pty"
	"ekesti.dev/etch-terminal/vt"
)

func TestUnixRealPTYCommandAndEnv(t *testing.T) {
	t.Parallel()

	sess, err := pty.StartSession(pty.Config{
		Command: "/bin/sh",
		Args:    []string{"-c", `printf "HELLO_PTY %s %s\n" "$TERM" "$COLORTERM"; exit 0`},
		Cols:    80,
		Rows:    10,
	}, pty.SessionOptions{})
	if err != nil {
		t.Fatalf("StartSession: %v", err)
	}
	defer sess.Close()

	if sess.PID() <= 0 {
		t.Errorf("expected positive PID, got %d", sess.PID())
	}

	select {
	case <-sess.Done():
	case <-time.After(5 * time.Second):
		t.Fatal("timed out waiting for real PTY command")
	}

	st, ok := sess.ExitStatus()
	if !ok || !st.Exited || st.Code != 0 {
		t.Fatalf("ExitStatus = (%+v,%v), want code 0", st, ok)
	}

	all := sess.Engine().SelectedText(sess.Engine().SelectAll())
	if !strings.Contains(all, "HELLO_PTY xterm-256color truecolor") {
		t.Errorf("terminal text = %q, want HELLO_PTY xterm-256color truecolor", all)
	}
}

func TestUnixRealPTYNonZeroExit(t *testing.T) {
	t.Parallel()

	sess, err := pty.StartSession(pty.Config{
		Command: "/bin/sh",
		Args:    []string{"-c", "exit 7"},
		Cols:    40,
		Rows:    10,
	}, pty.SessionOptions{})
	if err != nil {
		t.Fatalf("StartSession: %v", err)
	}
	defer sess.Close()

	select {
	case <-sess.Done():
	case <-time.After(5 * time.Second):
		t.Fatal("timed out waiting for non-zero exit")
	}

	st, ok := sess.ExitStatus()
	if !ok || st.Code != 7 {
		t.Fatalf("ExitStatus = (%+v,%v), want code 7", st, ok)
	}
}

func TestUnixRealPTYSignalExit(t *testing.T) {
	t.Parallel()

	sess, err := pty.StartSession(pty.Config{
		Command: "/bin/sh",
		Args:    []string{"-c", "echo READY; exec sleep 30"},
		Cols:    40,
		Rows:    10,
	}, pty.SessionOptions{})
	if err != nil {
		t.Fatalf("StartSession: %v", err)
	}
	defer sess.Close()

	// Wait until the shell prints READY so we know exec sleep is running.
	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		if len(sess.Engine().Search("READY", vt.SearchOptions{})) > 0 {
			break
		}
		time.Sleep(15 * time.Millisecond)
	}

	if err := sess.Signal(syscall.SIGTERM); err != nil {
		t.Fatalf("Signal(SIGTERM): %v", err)
	}

	select {
	case <-sess.Done():
	case <-time.After(5 * time.Second):
		t.Fatal("timed out waiting for SIGTERM exit")
	}

	st, ok := sess.ExitStatus()
	if !ok || st.Signal != syscall.SIGTERM || st.Code != 128+int(syscall.SIGTERM) {
		t.Fatalf("ExitStatus = (%+v,%v), want SIGTERM / %d", st, ok, 128+int(syscall.SIGTERM))
	}
}

func TestUnixRealPTYResizeAndInteractiveInput(t *testing.T) {
	t.Parallel()

	sess, err := pty.StartSession(pty.Config{
		Command: "/bin/sh",
		Args:    []string{"-c", `read line; printf "GOT:%s SIZE:" "$line"; stty size`},
		Cols:    80,
		Rows:    24,
	}, pty.SessionOptions{ResizeDebounce: -1})
	if err != nil {
		t.Fatalf("StartSession: %v", err)
	}
	defer sess.Close()

	if err := sess.ResizeImmediate(105, 33); err != nil {
		t.Fatalf("ResizeImmediate: %v", err)
	}
	if err := sess.SendText("ping\r"); err != nil {
		t.Fatalf("SendText: %v", err)
	}

	select {
	case <-sess.Done():
	case <-time.After(5 * time.Second):
		t.Fatal("timed out waiting for interactive command")
	}

	text := sess.Engine().SelectedText(sess.Engine().SelectAll())
	if !strings.Contains(text, "GOT:ping SIZE:33 105") {
		t.Errorf("terminal text = %q, want GOT:ping SIZE:33 105", text)
	}
}

func TestUnixRealPTYCloseTerminatesChild(t *testing.T) {
	t.Parallel()

	sess, err := pty.StartSession(pty.Config{
		Command: "/bin/sh",
		Args:    []string{"-c", "sleep 60"},
		Cols:    40,
		Rows:    10,
	}, pty.SessionOptions{})
	if err != nil {
		t.Fatalf("StartSession: %v", err)
	}

	done := make(chan error, 1)
	go func() { done <- sess.Close() }()

	select {
	case err := <-done:
		if err != nil {
			t.Errorf("Close returned error: %v", err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("Close hung on running child process")
	}
}
