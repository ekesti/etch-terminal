//go:build windows

package pty

import (
	"context"
	"errors"
	"io"
	"os"
	"os/exec"
	"sync"
	"sync/atomic"

	"github.com/charmbracelet/x/xpty"
	"golang.org/x/sys/windows"
)

type windowsPTY struct {
	pt     *xpty.ConPty
	cmd    *exec.Cmd
	pid    int
	closed atomic.Bool

	waitOnce   sync.Once
	waitStatus ExitStatus
	waitErr    error
}

func startPlatform(cfg Config) (PTY, error) {
	pt, err := xpty.NewConPty(cfg.Cols, cfg.Rows)
	if err != nil {
		return nil, err
	}

	cmd := exec.Command(cfg.Command, cfg.Args...)
	if cfg.Dir != "" {
		cmd.Dir = cfg.Dir
	}
	cmd.Env = BuildEnv(cfg.Env)

	if err := pt.Start(cmd); err != nil {
		_ = pt.Close()
		return nil, err
	}

	pid := 0
	if cmd.Process != nil {
		pid = cmd.Process.Pid
	}

	return &windowsPTY{
		pt:  pt,
		cmd: cmd,
		pid: pid,
	}, nil
}

func (w *windowsPTY) Read(p []byte) (int, error) {
	n, err := w.pt.Read(p)
	if err == nil {
		return n, nil
	}
	if errors.Is(err, os.ErrClosed) ||
		errors.Is(err, io.EOF) ||
		errors.Is(err, windows.ERROR_BROKEN_PIPE) ||
		errors.Is(err, windows.ERROR_PIPE_NOT_CONNECTED) {
		return n, io.EOF
	}
	return n, err
}

func (w *windowsPTY) Write(p []byte) (int, error) {
	if w.closed.Load() {
		return 0, ErrClosed
	}
	n, err := w.pt.Write(p)
	if errors.Is(err, os.ErrClosed) {
		return n, ErrClosed
	}
	return n, err
}

func (w *windowsPTY) Close() error {
	if !w.closed.CompareAndSwap(false, true) {
		return nil
	}
	err := w.pt.Close()
	if errors.Is(err, os.ErrClosed) {
		return nil
	}
	return err
}

func (w *windowsPTY) Resize(cols, rows int) error {
	if w.closed.Load() {
		return ErrClosed
	}
	if cols < 1 {
		cols = 1
	}
	if rows < 1 {
		rows = 1
	}
	return w.pt.Resize(cols, rows)
}

func (w *windowsPTY) ResizePixels(cols, rows, _, _ int) error {
	return w.Resize(cols, rows)
}

func (w *windowsPTY) Signal(sig os.Signal) error {
	if w.cmd == nil || w.cmd.Process == nil {
		return ErrClosed
	}
	if sig == os.Kill {
		return w.cmd.Process.Kill()
	}
	if err := w.cmd.Process.Signal(sig); err != nil {
		return w.cmd.Process.Kill()
	}
	return nil
}

func (w *windowsPTY) PID() int { return w.pid }

func (w *windowsPTY) Wait(ctx context.Context) (ExitStatus, error) {
	w.waitOnce.Do(func() {
		err := xpty.WaitProcess(ctx, w.cmd)
		st := ExitStatus{Exited: true}
		if err == nil {
			st.Code = 0
		} else {
			var exitErr *exec.ExitError
			if errors.As(err, &exitErr) {
				st.Code = exitErr.ExitCode()
			} else {
				st.Code = -1
				st.Err = err
				w.waitErr = err
			}
		}
		w.waitStatus = st
	})
	return w.waitStatus, w.waitErr
}
