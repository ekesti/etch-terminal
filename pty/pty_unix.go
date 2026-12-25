//go:build darwin || dragonfly || freebsd || linux || netbsd || openbsd || solaris

package pty

import (
	"context"
	"errors"
	"io"
	"os"
	"os/exec"
	"sync"
	"sync/atomic"
	"syscall"

	"github.com/charmbracelet/x/xpty"
)

type unixPTY struct {
	pt     *xpty.UnixPty
	cmd    *exec.Cmd
	pid    int
	closed atomic.Bool

	waitOnce   sync.Once
	waitStatus ExitStatus
	waitErr    error
}

func startPlatform(cfg Config) (PTY, error) {
	pt, err := xpty.NewUnixPty(cfg.Cols, cfg.Rows)
	if err != nil {
		return nil, err
	}

	if cfg.CellPixelWidth > 0 && cfg.CellPixelHeight > 0 {
		_ = pt.SetWinsize(cfg.Cols, cfg.Rows, cfg.Cols*cfg.CellPixelWidth, cfg.Rows*cfg.CellPixelHeight)
	}

	cmd := exec.Command(cfg.Command, cfg.Args...)
	if cfg.Dir != "" {
		cmd.Dir = cfg.Dir
	}
	cmd.Env = BuildEnv(cfg.Env)
	// Establish a new session and controlling TTY so job control and SIGINT work.
	cmd.SysProcAttr = &syscall.SysProcAttr{
		Setsid:  true,
		Setctty: true,
		Ctty:    0,
	}

	if err := pt.Start(cmd); err != nil {
		_ = pt.Close()
		return nil, err
	}

	// Close the parent's copy of the slave fd immediately so master.Read returns
	// EIO/EOF as soon as the child process (and any descendants) exits.
	_ = pt.Slave().Close()

	pid := 0
	if cmd.Process != nil {
		pid = cmd.Process.Pid
	}

	return &unixPTY{
		pt:  pt,
		cmd: cmd,
		pid: pid,
	}, nil
}

func (u *unixPTY) Read(p []byte) (int, error) {
	for {
		n, err := u.pt.Read(p)
		if err == nil {
			return n, nil
		}
		if errors.Is(err, syscall.EINTR) || errors.Is(err, syscall.EAGAIN) {
			if n > 0 {
				return n, nil
			}
			continue
		}
		// Linux returns EIO on the master fd once the slave side closes.
		if errors.Is(err, syscall.EIO) || errors.Is(err, os.ErrClosed) || errors.Is(err, io.EOF) {
			return n, io.EOF
		}
		return n, err
	}
}

func (u *unixPTY) Write(p []byte) (int, error) {
	if u.closed.Load() {
		return 0, ErrClosed
	}
	n, err := u.pt.Write(p)
	if errors.Is(err, os.ErrClosed) {
		return n, ErrClosed
	}
	return n, err
}

func (u *unixPTY) Close() error {
	if !u.closed.CompareAndSwap(false, true) {
		return nil
	}
	err := u.pt.Master().Close()
	if errors.Is(err, os.ErrClosed) {
		return nil
	}
	return err
}

func (u *unixPTY) Resize(cols, rows int) error {
	return u.ResizePixels(cols, rows, 0, 0)
}

func (u *unixPTY) ResizePixels(cols, rows, pixelWidth, pixelHeight int) error {
	if u.closed.Load() {
		return ErrClosed
	}
	if cols < 1 {
		cols = 1
	}
	if rows < 1 {
		rows = 1
	}
	return u.pt.SetWinsize(cols, rows, pixelWidth, pixelHeight)
}

func (u *unixPTY) Signal(sig os.Signal) error {
	if u.cmd == nil || u.cmd.Process == nil {
		return ErrClosed
	}
	if sysSig, ok := sig.(syscall.Signal); ok && u.pid > 0 {
		// Try signaling the process group first so shells and foreground children receive it.
		if err := syscall.Kill(-u.pid, sysSig); err == nil {
			return nil
		}
	}
	return u.cmd.Process.Signal(sig)
}

func (u *unixPTY) PID() int { return u.pid }

func (u *unixPTY) Wait(ctx context.Context) (ExitStatus, error) {
	type res struct {
		st  ExitStatus
		err error
	}
	done := make(chan res, 1)
	go func() {
		u.waitOnce.Do(func() {
			err := u.cmd.Wait()
			u.waitStatus = extractUnixExitStatus(u.cmd, err)
			if err != nil {
				var exitErr *exec.ExitError
				if !errors.As(err, &exitErr) {
					u.waitErr = err
				}
			}
		})
		done <- res{st: u.waitStatus, err: u.waitErr}
	}()

	select {
	case r := <-done:
		return r.st, r.err
	case <-ctx.Done():
		_ = u.Signal(syscall.SIGKILL)
		r := <-done
		if r.err == nil {
			r.st.Err = ctx.Err()
			return r.st, ctx.Err()
		}
		return r.st, r.err
	}
}

func extractUnixExitStatus(cmd *exec.Cmd, err error) ExitStatus {
	st := ExitStatus{Exited: true}
	if err == nil {
		st.Code = 0
		return st
	}
	var exitErr *exec.ExitError
	if errors.As(err, &exitErr) && exitErr.ProcessState != nil {
		if ws, ok := exitErr.ProcessState.Sys().(syscall.WaitStatus); ok {
			if ws.Signaled() {
				sig := ws.Signal()
				st.Signal = sig
				st.Code = 128 + int(sig)
				return st
			}
			st.Code = ws.ExitStatus()
			return st
		}
		st.Code = exitErr.ExitCode()
		return st
	}
	if cmd != nil && cmd.ProcessState != nil {
		st.Code = cmd.ProcessState.ExitCode()
	} else {
		st.Code = -1
	}
	st.Err = err
	return st
}
