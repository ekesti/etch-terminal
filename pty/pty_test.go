package pty_test

import (
	"fmt"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"ekesti.dev/etch-terminal/pty"
	"ekesti.dev/etch-terminal/vt"
)

func TestBuildEnvAndDefaultShell(t *testing.T) {
	t.Parallel()

	sh, _ := pty.DefaultShell()
	if sh == "" {
		t.Fatal("DefaultShell returned empty program")
	}

	env := pty.BuildEnv([]string{"CUSTOM_VAR=123", "TERM=xterm-kitty"})
	seen := make(map[string]int)
	var gotTerm, gotColorTerm, gotCustom string
	for _, kv := range env {
		k, v, ok := strings.Cut(kv, "=")
		if !ok {
			t.Errorf("malformed env entry %q", kv)
			continue
		}
		seen[k]++
		switch k {
		case "TERM":
			gotTerm = v
		case "COLORTERM":
			gotColorTerm = v
		case "CUSTOM_VAR":
			gotCustom = v
		}
	}
	if gotTerm != "xterm-kitty" {
		t.Errorf("TERM = %q, want xterm-kitty", gotTerm)
	}
	if gotColorTerm != "truecolor" {
		t.Errorf("COLORTERM = %q, want truecolor", gotColorTerm)
	}
	if gotCustom != "123" {
		t.Errorf("CUSTOM_VAR = %q, want 123", gotCustom)
	}
	if seen["TERM"] != 1 || seen["COLORTERM"] != 1 || seen["CUSTOM_VAR"] != 1 {
		t.Errorf("duplicate env keys: TERM=%d COLORTERM=%d CUSTOM_VAR=%d", seen["TERM"], seen["COLORTERM"], seen["CUSTOM_VAR"])
	}
}

func TestSessionMockIOAndResponseForwarding(t *testing.T) {
	t.Parallel()

	mock := pty.NewMockPTY()
	var outputCalls atomic.Int32
	var exitStatus atomic.Value

	sess, err := pty.NewSession(mock, pty.SessionOptions{
		TerminalOptions: vt.Options{Cols: 40, Rows: 10},
		NotifyInterval:  -1,
		ResizeDebounce:  -1,
		OnOutput:        func() { outputCalls.Add(1) },
		OnExit:          func(st pty.ExitStatus) { exitStatus.Store(st) },
	})
	if err != nil {
		t.Fatalf("NewSession: %v", err)
	}
	defer sess.Close()

	// Feed text + DSR cursor position query (\x1b[6n) + enable bracketed paste (?2004h).
	mock.FeedOutputString("hello\x1b[6n\x1b[?2004h")

	// Session.responseLoop must automatically write the DSR reply back to mock PTY.
	reply, ok := mock.WaitInput(2 * time.Second)
	if !ok || !strings.Contains(string(reply), "\x1b[1;6R") {
		t.Fatalf("DSR reply = %q (ok=%v), want \\x1b[1;6R", string(reply), ok)
	}

	// Send key & bracketed paste.
	if err := sess.SendKey(vt.KeyEvent{Code: 'c', Mod: vt.ModCtrl}); err != nil {
		t.Fatalf("SendKey: %v", err)
	}
	if err := sess.Paste("world"); err != nil {
		t.Fatalf("Paste: %v", err)
	}
	in, ok := mock.WaitInput(2 * time.Second)
	if !ok {
		t.Fatalf("timed out waiting for input")
	}
	// Drain any trailing bytes if Paste landed right after WaitInput returned.
	deadline := time.Now().Add(500 * time.Millisecond)
	for !strings.Contains(string(in), "\x1b[200~world\x1b[201~") && time.Now().Before(deadline) {
		if more, ok := mock.WaitInput(50 * time.Millisecond); ok {
			in = append(in, more...)
		}
	}
	if !strings.Contains(string(in), "\x03") || !strings.Contains(string(in), "\x1b[200~world\x1b[201~") {
		t.Errorf("input = %q, want Ctrl+C and bracketed paste", string(in))
	}

	// Terminate mock process and verify OnExit fires after output drain.
	mock.FeedOutputString(" done")
	mock.Exit(3)
	select {
	case <-sess.Done():
	case <-time.After(2 * time.Second):
		t.Fatal("timed out waiting for session exit")
	}

	st, ok := sess.ExitStatus()
	if !ok || !st.Exited || st.Code != 3 {
		t.Fatalf("ExitStatus = (%+v, %v), want code 3", st, ok)
	}
	if got := sess.Engine().Text(vt.Pos{Col: 0, Row: 0}, vt.Pos{Col: 39, Row: 0}); got != "hello done" {
		t.Errorf("screen row 0 = %q, want %q", got, "hello done")
	}
	if outputCalls.Load() == 0 {
		t.Errorf("expected OnOutput to be called")
	}
	if cbSt, ok := exitStatus.Load().(pty.ExitStatus); !ok || cbSt.Code != 3 {
		t.Errorf("OnExit callback got %v, want code 3", exitStatus.Load())
	}
}

func TestSessionOutputFloodCoalescing(t *testing.T) {
	t.Parallel()

	mock := pty.NewMockPTY()
	var notifyCount atomic.Int64
	var outputAfterExit atomic.Bool
	var exited atomic.Bool

	sess, err := pty.NewSession(mock, pty.SessionOptions{
		TerminalOptions: vt.Options{Cols: 80, Rows: 24, ScrollbackLines: 5000},
		NotifyInterval:  15 * time.Millisecond,
		OnOutput: func() {
			if exited.Load() {
				outputAfterExit.Store(true)
			}
			notifyCount.Add(1)
		},
		OnExit: func(pty.ExitStatus) {
			exited.Store(true)
		},
	})
	if err != nil {
		t.Fatalf("NewSession: %v", err)
	}
	defer sess.Close()

	// Flood 2000 separate writes to simulate `cat` spam.
	const totalLines = 2000
	for i := 0; i < totalLines; i++ {
		mock.FeedOutputString(fmt.Sprintf("flood-line-%04d\r\n", i))
	}
	mock.Exit(0)

	select {
	case <-sess.Done():
	case <-time.After(5 * time.Second):
		t.Fatal("timed out draining flood")
	}

	if outputAfterExit.Load() {
		t.Errorf("OnOutput fired after OnExit")
	}
	n := notifyCount.Load()
	if n == 0 {
		t.Errorf("expected at least 1 OnOutput notification")
	}
	if n > 200 {
		t.Errorf("expected flood coalescing (got %d notifications for %d writes)", n, totalLines)
	}
	// Verify the final line made it all the way into the terminal engine.
	matches := sess.Engine().Search("flood-line-1999", vt.SearchOptions{})
	if len(matches) != 1 {
		t.Errorf("expected final flood line in terminal, got %d matches", len(matches))
	}
}

func TestSessionResizeDebounceAndExternalEngine(t *testing.T) {
	t.Parallel()

	eng := vt.New(vt.Options{Cols: 80, Rows: 24})
	defer eng.Close()

	mock := pty.NewMockPTY()
	sess, err := pty.NewSession(mock, pty.SessionOptions{
		Engine:         eng,
		ResizeDebounce: 25 * time.Millisecond,
	})
	if err != nil {
		t.Fatalf("NewSession: %v", err)
	}

	// Rapid burst of 20 resizes should update engine immediately and debounce PTY.
	for i := 1; i <= 20; i++ {
		if err := sess.ResizePixels(80+i, 24+i, 8, 16); err != nil {
			t.Fatalf("ResizePixels: %v", err)
		}
	}
	cols, rows := eng.Size()
	if cols != 100 || rows != 44 {
		t.Fatalf("engine size = %dx%d, want 100x44", cols, rows)
	}

	// Wait for debounce to fire.
	deadline := time.Now().Add(1 * time.Second)
	for len(mock.Resizes()) == 0 && time.Now().Before(deadline) {
		time.Sleep(5 * time.Millisecond)
	}
	resizes := mock.Resizes()
	if len(resizes) == 0 || len(resizes) >= 20 {
		t.Fatalf("expected debounced PTY resizes (1..19), got %d: %+v", len(resizes), resizes)
	}
	last := resizes[len(resizes)-1]
	if last.Cols != 100 || last.Rows != 44 || last.PixelWidth != 800 || last.PixelHeight != 704 {
		t.Errorf("last resize = %+v, want 100x44 (800x704 px)", last)
	}

	// Closing session with external engine must not close the engine or hang.
	if err := sess.Close(); err != nil {
		t.Fatalf("Close: %v", err)
	}
	if _, err := eng.Write([]byte("still-alive")); err != nil {
		t.Errorf("external engine closed unexpectedly: %v", err)
	}
}

func BenchmarkSessionThroughput(b *testing.B) {
	chunk := []byte(strings.Repeat("\x1b[32mbenchmark-output-line\x1b[0m 0123456789abcdef\r\n", 128))
	b.SetBytes(int64(len(chunk)))

	for b.Loop() {
		mock := pty.NewMockPTY()
		sess, err := pty.NewSession(mock, pty.SessionOptions{
			TerminalOptions: vt.Options{Cols: 100, Rows: 30, ScrollbackLines: 1000},
		})
		if err != nil {
			b.Fatal(err)
		}
		mock.FeedOutput(chunk)
		mock.Exit(0)
		<-sess.Done()
		_ = sess.Close()
	}
}
