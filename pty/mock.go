package pty

import (
	"context"
	"io"
	"os"
	"sync"
	"time"
)

// MockPTY is an in-memory, deterministic PTY implementation for headless tests
// and UI testing without spawning OS child processes.
type MockPTY struct {
	mu      sync.Mutex
	outCond *sync.Cond
	outBuf  []byte

	inBuf     []byte
	inNotify  chan struct{}
	resizes   []Size
	signals   []os.Signal
	closed    bool
	exited    bool
	exitState ExitStatus
	exitCh    chan struct{}
}

var _ PTY = (*MockPTY)(nil)

// NewMockPTY creates a new in-memory MockPTY.
func NewMockPTY() *MockPTY {
	m := &MockPTY{
		inNotify: make(chan struct{}, 1),
		exitCh:   make(chan struct{}),
	}
	m.outCond = sync.NewCond(&m.mu)
	return m
}

// FeedOutput enqueues bytes that will be read from the PTY (simulating program stdout).
func (m *MockPTY) FeedOutput(p []byte) {
	if len(p) == 0 {
		return
	}
	m.mu.Lock()
	if !m.closed && !m.exited {
		m.outBuf = append(m.outBuf, p...)
		m.outCond.Signal()
	}
	m.mu.Unlock()
}

// FeedOutputString enqueues string bytes simulating program stdout.
func (m *MockPTY) FeedOutputString(s string) {
	m.FeedOutput([]byte(s))
}

// DrainInput returns and clears all bytes written to the PTY stdin so far.
func (m *MockPTY) DrainInput() []byte {
	m.mu.Lock()
	defer m.mu.Unlock()
	if len(m.inBuf) == 0 {
		return nil
	}
	out := append([]byte(nil), m.inBuf...)
	m.inBuf = m.inBuf[:0]
	return out
}

// WaitInput waits up to timeout for at least one byte to be written to the PTY
// stdin, returning the drained bytes and true, or (nil, false) on timeout.
func (m *MockPTY) WaitInput(timeout time.Duration) ([]byte, bool) {
	if b := m.DrainInput(); len(b) > 0 {
		return b, true
	}
	timer := time.NewTimer(timeout)
	defer timer.Stop()
	for {
		select {
		case <-m.inNotify:
			if b := m.DrainInput(); len(b) > 0 {
				return b, true
			}
		case <-timer.C:
			b := m.DrainInput()
			return b, len(b) > 0
		}
	}
}

// Resizes returns a snapshot of all Resize / ResizePixels calls recorded.
func (m *MockPTY) Resizes() []Size {
	m.mu.Lock()
	defer m.mu.Unlock()
	return append([]Size(nil), m.resizes...)
}

// Signals returns a snapshot of all Signal calls recorded.
func (m *MockPTY) Signals() []os.Signal {
	m.mu.Lock()
	defer m.mu.Unlock()
	return append([]os.Signal(nil), m.signals...)
}

// Exit terminates the mock process with exit code and delivers EOF after any
// already-buffered output is drained.
func (m *MockPTY) Exit(code int) {
	m.exitWith(ExitStatus{Code: code, Exited: true})
}

// ExitWithSignal terminates the mock process as if killed by sig.
func (m *MockPTY) ExitWithSignal(sig os.Signal, code int) {
	m.exitWith(ExitStatus{Code: code, Signal: sig, Exited: true})
}

func (m *MockPTY) exitWith(st ExitStatus) {
	m.mu.Lock()
	if !m.exited {
		m.exited = true
		m.exitState = st
		close(m.exitCh)
		m.outCond.Broadcast()
	}
	m.mu.Unlock()
}

// Read implements PTY.
func (m *MockPTY) Read(p []byte) (int, error) {
	m.mu.Lock()
	defer m.mu.Unlock()

	for len(m.outBuf) == 0 && !m.closed && !m.exited {
		m.outCond.Wait()
	}
	if len(m.outBuf) == 0 {
		return 0, io.EOF
	}
	n := copy(p, m.outBuf)
	if n == len(m.outBuf) {
		m.outBuf = m.outBuf[:0]
	} else {
		copy(m.outBuf, m.outBuf[n:])
		m.outBuf = m.outBuf[:len(m.outBuf)-n]
	}
	return n, nil
}

// Write implements PTY.
func (m *MockPTY) Write(p []byte) (int, error) {
	m.mu.Lock()
	if m.closed {
		m.mu.Unlock()
		return 0, ErrClosed
	}
	m.inBuf = append(m.inBuf, p...)
	m.mu.Unlock()

	select {
	case m.inNotify <- struct{}{}:
	default:
	}
	return len(p), nil
}

// Close implements PTY.
func (m *MockPTY) Close() error {
	m.mu.Lock()
	if !m.closed {
		m.closed = true
		if !m.exited {
			m.exited = true
			m.exitState = ExitStatus{Code: 0, Exited: true}
			close(m.exitCh)
		}
		m.outCond.Broadcast()
	}
	m.mu.Unlock()
	return nil
}

// Resize implements PTY.
func (m *MockPTY) Resize(cols, rows int) error {
	return m.ResizePixels(cols, rows, 0, 0)
}

// ResizePixels implements PTY.
func (m *MockPTY) ResizePixels(cols, rows, pixelWidth, pixelHeight int) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.closed {
		return ErrClosed
	}
	m.resizes = append(m.resizes, Size{
		Cols:        cols,
		Rows:        rows,
		PixelWidth:  pixelWidth,
		PixelHeight: pixelHeight,
	})
	return nil
}

// Wait implements PTY.
func (m *MockPTY) Wait(ctx context.Context) (ExitStatus, error) {
	select {
	case <-m.exitCh:
		m.mu.Lock()
		st := m.exitState
		m.mu.Unlock()
		return st, st.Err
	case <-ctx.Done():
		return ExitStatus{Code: -1, Err: ctx.Err(), Exited: true}, ctx.Err()
	}
}

// Signal implements PTY.
func (m *MockPTY) Signal(sig os.Signal) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.closed {
		return ErrClosed
	}
	m.signals = append(m.signals, sig)
	return nil
}

// PID implements PTY.
func (m *MockPTY) PID() int { return 0 }
