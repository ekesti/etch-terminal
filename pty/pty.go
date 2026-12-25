// Package pty provides a pure-Go cross-platform pseudo-terminal (Unix PTY and
// Windows ConPTY), an in-memory MockPTY for deterministic testing, shell and
// environment helpers, and a high-throughput Session bridging PTY I/O with a
// vt.Engine.
package pty

import (
	"context"
	"errors"
	"io"
	"os"
)

// ErrUnsupported is returned when PTY creation is not supported on the current OS.
var ErrUnsupported = errors.New("pty: unsupported platform")

// ErrClosed is returned when operating on a closed PTY or Session.
var ErrClosed = errors.New("pty: closed")

// Size represents terminal grid dimensions and optional cell/window pixel dimensions.
type Size struct {
	Cols        int
	Rows        int
	PixelWidth  int
	PixelHeight int
}

// ExitStatus describes how the child process attached to a PTY terminated.
type ExitStatus struct {
	// Code is the process exit code (0 on success; 128+sig on Unix signals).
	Code int
	// Signal is non-nil when terminated by a signal on Unix.
	Signal os.Signal
	// Err is any non-exit wait error (such as context cancellation).
	Err error
	// Exited is true once the child process has terminated.
	Exited bool
}

// Config specifies how to spawn a command attached to a new PTY.
type Config struct {
	// Command is the executable to run. When empty, DefaultShell() is used.
	Command string
	// Args are arguments passed to Command (excluding argv[0]).
	Args []string
	// Dir is the initial working directory (empty inherits current directory).
	Dir string
	// Env specifies additional or overriding KEY=VALUE environment entries.
	// BuildEnv automatically ensures TERM=xterm-256color and COLORTERM=truecolor
	// unless explicitly overridden here.
	Env []string
	// Cols and Rows set the initial PTY window size (default 80x24).
	Cols int
	Rows int
	// CellPixelWidth and CellPixelHeight optionally specify pixel cell size for
	// TIOCSWINSZ pixel dimensions.
	CellPixelWidth  int
	CellPixelHeight int
}

// PTY is the platform-independent contract for a running pseudo-terminal.
type PTY interface {
	io.ReadWriteCloser

	// Resize updates the PTY window size in character cells.
	Resize(cols, rows int) error
	// ResizePixels updates the PTY window size with cell grid and pixel dimensions.
	ResizePixels(cols, rows, pixelWidth, pixelHeight int) error
	// Wait blocks until the child process exits or ctx is canceled.
	Wait(ctx context.Context) (ExitStatus, error)
	// Signal delivers an OS signal to the child process (or its process group on Unix).
	Signal(sig os.Signal) error
	// PID returns the OS process ID of the child, or 0 for in-memory mocks.
	PID() int
}

// Start spawns a child process attached to a real OS pseudo-terminal
// (Unix PTY on macOS/Linux/BSD, ConPTY on Windows).
func Start(cfg Config) (PTY, error) {
	if cfg.Cols <= 0 {
		cfg.Cols = 80
	}
	if cfg.Rows <= 0 {
		cfg.Rows = 24
	}
	if cfg.Command == "" {
		cfg.Command, cfg.Args = DefaultShell()
	}
	return startPlatform(cfg)
}
