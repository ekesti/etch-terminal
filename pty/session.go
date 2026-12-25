package pty

import (
	"context"
	"errors"
	"io"
	"os"
	"sync"
	"sync/atomic"
	"time"

	"ekesti.dev/etch-terminal/vt"
)

const (
	defaultReadBufSize    = 32 * 1024
	defaultNotifyInterval = 8 * time.Millisecond
	defaultResizeDebounce = 16 * time.Millisecond
)

// SessionOptions configures a PTY ↔ vt.Engine Session.
type SessionOptions struct {
	// Engine is the virtual terminal to drive. If nil, a new *vt.Terminal is
	// created using TerminalOptions (and closed when the Session closes).
	Engine vt.Engine
	// TerminalOptions configures the auto-created *vt.Terminal when Engine is nil.
	TerminalOptions vt.Options

	// NotifyInterval sets the minimum interval between OnOutput callbacks during
	// sustained output floods (default 8ms, ~120fps cap). Interactive single
	// bursts after idle fire immediately. Set < 0 to disable throttling.
	NotifyInterval time.Duration
	// ResizeDebounce debounces PTY TIOCSWINSZ / ConPTY resizes during window
	// drag (default 16ms). The vt.Engine is resized immediately; set < 0 to
	// disable PTY resize debouncing.
	ResizeDebounce time.Duration

	// OnOutput is called on a dedicated goroutine (never concurrently with
	// itself) whenever new output has been parsed into the vt.Engine.
	OnOutput func()
	// OnExit is called once after the child exits AND all remaining PTY output
	// has been drained into the vt.Engine.
	OnExit func(ExitStatus)
}

// Session bridges a running PTY with a vt.Engine using batched reads,
// coalesced output notifications, debounced PTY resizes, and automatic
// emulator response forwarding (DSR, DA, OSC 10/11/52, Kitty queries).
type Session struct {
	pt          PTY
	eng         vt.Engine
	ownsEngine  bool
	onOutput    func()
	onExit      func(ExitStatus)
	notifyEvery time.Duration
	resizeDelay time.Duration

	ctx    context.Context
	cancel context.CancelFunc

	readDone chan struct{}
	done     chan struct{}
	wg       sync.WaitGroup

	notifyTrigger chan struct{}
	notifyStop    chan struct{}
	notifyDone    chan struct{}

	resizeMu      sync.Mutex
	resizeTimer   *time.Timer
	pendingResize Size
	hasPending    bool

	statusMu   sync.RWMutex
	exitStatus ExitStatus
	exited     bool

	closed atomic.Bool
}

// NewSession attaches an existing PTY (such as *MockPTY or one returned by
// Start) to a vt.Engine and starts the background I/O loops.
func NewSession(pt PTY, opts SessionOptions) (*Session, error) {
	if pt == nil {
		return nil, errors.New("pty: nil PTY")
	}
	eng := opts.Engine
	ownsEngine := false
	if eng == nil {
		eng = vt.New(opts.TerminalOptions)
		ownsEngine = true
	}

	notifyEvery := opts.NotifyInterval
	if notifyEvery == 0 {
		notifyEvery = defaultNotifyInterval
	} else if notifyEvery < 0 {
		notifyEvery = 0
	}

	resizeDelay := opts.ResizeDebounce
	if resizeDelay == 0 {
		resizeDelay = defaultResizeDebounce
	} else if resizeDelay < 0 {
		resizeDelay = 0
	}

	ctx, cancel := context.WithCancel(context.Background())
	s := &Session{
		pt:            pt,
		eng:           eng,
		ownsEngine:    ownsEngine,
		onOutput:      opts.OnOutput,
		onExit:        opts.OnExit,
		notifyEvery:   notifyEvery,
		resizeDelay:   resizeDelay,
		ctx:           ctx,
		cancel:        cancel,
		readDone:      make(chan struct{}),
		done:          make(chan struct{}),
		notifyTrigger: make(chan struct{}, 1),
		notifyStop:    make(chan struct{}),
		notifyDone:    make(chan struct{}),
	}

	s.wg.Add(4)
	go s.notifyLoop()
	go s.readLoop()
	go s.responseLoop()
	go s.waitLoop()

	return s, nil
}

// StartSession spawns a real OS PTY process using cfg and attaches it to a new Session.
func StartSession(cfg Config, opts SessionOptions) (*Session, error) {
	if opts.Engine == nil {
		if opts.TerminalOptions.Cols <= 0 {
			opts.TerminalOptions.Cols = cfg.Cols
		}
		if opts.TerminalOptions.Rows <= 0 {
			opts.TerminalOptions.Rows = cfg.Rows
		}
		if opts.TerminalOptions.CellPixelWidth <= 0 {
			opts.TerminalOptions.CellPixelWidth = cfg.CellPixelWidth
		}
		if opts.TerminalOptions.CellPixelHeight <= 0 {
			opts.TerminalOptions.CellPixelHeight = cfg.CellPixelHeight
		}
	}
	if cfg.Cols <= 0 && opts.Engine != nil {
		cfg.Cols, cfg.Rows = opts.Engine.Size()
	}
	pt, err := Start(cfg)
	if err != nil {
		return nil, err
	}
	sess, err := NewSession(pt, opts)
	if err != nil {
		_ = pt.Close()
		return nil, err
	}
	return sess, nil
}

func (s *Session) signalOutput() {
	if s.onOutput == nil {
		return
	}
	select {
	case s.notifyTrigger <- struct{}{}:
	default:
	}
}

func (s *Session) notifyLoop() {
	defer s.wg.Done()
	defer close(s.notifyDone)
	if s.onOutput == nil {
		<-s.notifyStop
		return
	}

	var (
		lastFire time.Time
		pending  bool
		timer    *time.Timer
		timerCh  <-chan time.Time
	)
	stopTimer := func() {
		if timer != nil {
			if !timer.Stop() {
				select {
				case <-timer.C:
				default:
				}
			}
			timerCh = nil
		}
	}
	defer stopTimer()

	fire := func() {
		pending = false
		lastFire = time.Now()
		s.onOutput()
	}

	for {
		select {
		case <-s.notifyTrigger:
			if s.notifyEvery == 0 {
				fire()
				continue
			}
			elapsed := time.Since(lastFire)
			if lastFire.IsZero() || elapsed >= s.notifyEvery {
				stopTimer()
				fire()
			} else if !pending {
				pending = true
				wait := s.notifyEvery - elapsed
				if timer == nil {
					timer = time.NewTimer(wait)
				} else {
					timer.Reset(wait)
				}
				timerCh = timer.C
			}
		case <-timerCh:
			timerCh = nil
			if pending {
				fire()
			}
		case <-s.notifyStop:
			stopTimer()
			// Flush any final coalesced update before shutdown/exit callback.
			select {
			case <-s.notifyTrigger:
				pending = true
			default:
			}
			if pending {
				fire()
			}
			return
		}
	}
}

func (s *Session) readLoop() {
	defer s.wg.Done()
	defer close(s.readDone)

	buf := make([]byte, defaultReadBufSize)
	for {
		n, err := s.pt.Read(buf)
		if n > 0 {
			_, _ = s.eng.Write(buf[:n])
			s.signalOutput()
		}
		if err != nil {
			if errors.Is(err, io.EOF) || errors.Is(err, ErrClosed) || s.closed.Load() {
				return
			}
			return
		}
	}
}

func (s *Session) responseLoop() {
	defer s.wg.Done()

	buf := make([]byte, 4096)
	for {
		n, err := s.eng.ReadContext(s.ctx, buf)
		if n > 0 && !s.closed.Load() {
			_, _ = s.pt.Write(buf[:n])
		}
		if err != nil {
			return
		}
	}
}

func (s *Session) waitLoop() {
	defer s.wg.Done()
	defer close(s.done)

	st, err := s.pt.Wait(s.ctx)
	if err != nil && st.Err == nil {
		st.Err = err
	}
	st.Exited = true

	// Ensure all remaining stdout bytes written before exit are parsed into
	// the vt.Engine before firing OnExit.
	<-s.readDone

	// Stop the coalescing notifier and wait for any final OnOutput to finish
	// before firing OnExit.
	close(s.notifyStop)
	<-s.notifyDone

	s.statusMu.Lock()
	s.exitStatus = st
	s.exited = true
	s.statusMu.Unlock()

	if s.onExit != nil {
		s.onExit(st)
	}
}

// Engine returns the attached virtual terminal engine.
func (s *Session) Engine() vt.Engine { return s.eng }

// PTY returns the underlying PTY handle.
func (s *Session) PTY() PTY { return s.pt }

// PID returns the child process ID (0 for MockPTY).
func (s *Session) PID() int { return s.pt.PID() }

// WriteInput writes raw bytes directly to the PTY stdin.
func (s *Session) WriteInput(p []byte) (int, error) {
	if s.closed.Load() {
		return 0, ErrClosed
	}
	if len(p) == 0 {
		return 0, nil
	}
	return s.pt.Write(p)
}

// SendKey encodes ev using the attached vt.Engine's active modes and writes it to the PTY.
func (s *Session) SendKey(ev vt.KeyEvent) error {
	seq := s.eng.EncodeKey(ev)
	if len(seq) == 0 {
		return nil
	}
	_, err := s.WriteInput(seq)
	return err
}

// SendMouse encodes ev using the attached vt.Engine's active mouse mode and writes it to the PTY.
func (s *Session) SendMouse(ev vt.MouseEvent) error {
	seq := s.eng.EncodeMouse(ev)
	if len(seq) == 0 {
		return nil
	}
	_, err := s.WriteInput(seq)
	return err
}

// SendText writes literal UTF-8 text to the PTY.
func (s *Session) SendText(text string) error {
	if text == "" {
		return nil
	}
	_, err := s.WriteInput([]byte(text))
	return err
}

// Paste encodes text (honoring bracketed paste mode) and writes it to the PTY.
func (s *Session) Paste(text string) error {
	seq := s.eng.EncodePaste(text)
	if len(seq) == 0 {
		return nil
	}
	_, err := s.WriteInput(seq)
	return err
}

// Focus writes a focus-in report to the PTY if DEC mode 1004 is enabled.
func (s *Session) Focus() error {
	seq := s.eng.EncodeFocus(true)
	if len(seq) == 0 {
		return nil
	}
	_, err := s.WriteInput(seq)
	return err
}

// Blur writes a focus-out report to the PTY if DEC mode 1004 is enabled.
func (s *Session) Blur() error {
	seq := s.eng.EncodeFocus(false)
	if len(seq) == 0 {
		return nil
	}
	_, err := s.WriteInput(seq)
	return err
}

// Resize updates the vt.Engine immediately and schedules a debounced PTY resize.
func (s *Session) Resize(cols, rows int) error {
	return s.ResizePixels(cols, rows, 0, 0)
}

// ResizePixels updates the vt.Engine immediately (including cell pixel metrics
// when non-zero) and schedules a debounced PTY window size update.
func (s *Session) ResizePixels(cols, rows, cellPixelWidth, cellPixelHeight int) error {
	if s.closed.Load() {
		return ErrClosed
	}
	if cols < 1 {
		cols = 1
	}
	if rows < 1 {
		rows = 1
	}

	s.eng.Resize(cols, rows)
	if cellPixelWidth > 0 && cellPixelHeight > 0 {
		s.eng.SetCellPixelSize(cellPixelWidth, cellPixelHeight)
	}

	pxW := cols * cellPixelWidth
	pxH := rows * cellPixelHeight
	if s.resizeDelay == 0 {
		return s.pt.ResizePixels(cols, rows, pxW, pxH)
	}

	s.resizeMu.Lock()
	s.pendingResize = Size{Cols: cols, Rows: rows, PixelWidth: pxW, PixelHeight: pxH}
	s.hasPending = true
	if s.resizeTimer == nil {
		s.resizeTimer = time.AfterFunc(s.resizeDelay, s.flushPendingResize)
	} else {
		s.resizeTimer.Reset(s.resizeDelay)
	}
	s.resizeMu.Unlock()
	return nil
}

// ResizeImmediate updates both the vt.Engine and PTY synchronously without debounce.
func (s *Session) ResizeImmediate(cols, rows int) error {
	if s.closed.Load() {
		return ErrClosed
	}
	if cols < 1 {
		cols = 1
	}
	if rows < 1 {
		rows = 1
	}
	s.resizeMu.Lock()
	if s.resizeTimer != nil {
		s.resizeTimer.Stop()
	}
	s.hasPending = false
	s.resizeMu.Unlock()

	s.eng.Resize(cols, rows)
	return s.pt.Resize(cols, rows)
}

func (s *Session) flushPendingResize() {
	s.resizeMu.Lock()
	if !s.hasPending || s.closed.Load() {
		s.resizeMu.Unlock()
		return
	}
	sz := s.pendingResize
	s.hasPending = false
	s.resizeMu.Unlock()

	_ = s.pt.ResizePixels(sz.Cols, sz.Rows, sz.PixelWidth, sz.PixelHeight)
}

// Signal delivers an OS signal to the child process.
func (s *Session) Signal(sig os.Signal) error {
	if s.closed.Load() {
		return ErrClosed
	}
	return s.pt.Signal(sig)
}

// Done returns a channel closed once the child process exits, all output has
// been drained into the vt.Engine, and OnExit has finished.
func (s *Session) Done() <-chan struct{} { return s.done }

// ExitStatus returns the child's exit status and true if it has exited.
func (s *Session) ExitStatus() (ExitStatus, bool) {
	s.statusMu.RLock()
	st, ok := s.exitStatus, s.exited
	s.statusMu.RUnlock()
	return st, ok
}

// Running reports whether the session is open and the child has not exited.
func (s *Session) Running() bool {
	if s.closed.Load() {
		return false
	}
	s.statusMu.RLock()
	exited := s.exited
	s.statusMu.RUnlock()
	return !exited
}

// Close terminates the PTY (if still running), closes the owned vt.Engine, and
// waits for all background goroutines to exit cleanly.
func (s *Session) Close() error {
	if !s.closed.CompareAndSwap(false, true) {
		return nil
	}

	s.resizeMu.Lock()
	if s.resizeTimer != nil {
		s.resizeTimer.Stop()
	}
	s.hasPending = false
	s.resizeMu.Unlock()

	s.cancel()
	ptErr := s.pt.Close()

	// Wait for all background loops (readLoop, responseLoop, notifyLoop,
	// waitLoop) to stop before closing the owned vt.Engine.
	s.wg.Wait()

	var engErr error
	if s.ownsEngine {
		engErr = s.eng.Close()
	}

	return errors.Join(ptErr, engErr)
}
