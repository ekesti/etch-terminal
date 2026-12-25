package vt

import (
	"bytes"
	"context"
	"fmt"
	"image/color"
	"io"
	"maps"
	"strings"
	"sync"
	"sync/atomic"

	"charm.land/cvt"
	uv "github.com/charmbracelet/ultraviolet"
	"github.com/charmbracelet/x/ansi"
)

const (
	maxRespBufBytes = 256 * 1024
)

var pipeFlushMagic = []byte{0xff, 0x00, 0xfe, 0x01, 'e', 't', 'c', 'h', '-', 'v', 't', '-', 's', 'y', 'n', 'c'}

// Terminal is a thread-safe virtual terminal implementing Engine on top of
// charm.land/cvt.
type Terminal struct {
	mu      sync.RWMutex
	emu     *cvt.Emulator
	gen     uint64
	rowGens []uint64

	cols int
	rows int

	cb                  Callbacks
	clipboardReadPolicy ClipboardPolicy
	noClipboardWrite    bool
	linkProvider        LinkProvider

	modes           Modes
	title           string
	iconName        string
	rawCWD          string
	cwd             string
	progress        Progress
	shellStatus     ShellStatus
	lastExitCode    int
	hasExitCode     bool
	commandStartPos Pos
	hasCommandStart bool

	defaultFg        Color
	defaultBg        Color
	defaultCur       Color
	oscFg            Color
	oscBg            Color
	oscCur           Color
	paletteOverrides map[uint8]Color

	// Event queue populated while mu is locked and dispatched after unlock.
	pendingEvents []func()

	// Non-blocking response queue draining cvt.Emulator's unbuffered io.Pipe.
	respMu     sync.Mutex
	respCond   *sync.Cond
	respBuf    []byte
	respClosed bool
	capturing  bool
	captureBuf []byte
	flushAck   chan struct{}
	drainDone  chan struct{}
	closed     atomic.Bool
}

var _ Engine = (*Terminal)(nil)

// New creates a new Terminal backed by charm.land/cvt with the given options.
func New(opts Options) *Terminal {
	cols := opts.Cols
	if cols <= 0 {
		cols = DefaultCols
	}
	rows := opts.Rows
	if rows <= 0 {
		rows = DefaultRows
	}

	emu := cvt.NewEmulator(cols, rows)
	switch {
	case opts.ScrollbackLines < 0:
		emu.SetScrollbackSize(1)
		emu.Scrollback().SetSink(func(uv.Line) {})
	case opts.ScrollbackLines > 0:
		emu.SetScrollbackSize(opts.ScrollbackLines)
	default:
		emu.SetScrollbackSize(DefaultScrollbackLines)
	}

	if opts.CellPixelWidth > 0 && opts.CellPixelHeight > 0 {
		emu.SetCellSize(opts.CellPixelWidth, opts.CellPixelHeight)
	}

	t := &Terminal{
		emu:                 emu,
		gen:                 1,
		rowGens:             make([]uint64, rows),
		cols:                cols,
		rows:                rows,
		cb:                  opts.Callbacks,
		clipboardReadPolicy: opts.ClipboardReadPolicy,
		noClipboardWrite:    opts.NoClipboardWrite,
		linkProvider:        opts.LinkProvider,
		defaultFg:           opts.DefaultFg,
		defaultBg:           opts.DefaultBg,
		defaultCur:          opts.DefaultCursor,
		modes: Modes{
			AutoWrap: true,
		},
		flushAck:  make(chan struct{}, 1),
		drainDone: make(chan struct{}),
	}
	t.respCond = sync.NewCond(&t.respMu)
	for i := range t.rowGens {
		t.rowGens[i] = t.gen
	}

	t.applyDefaultColorsLocked()
	t.wireCallbacksLocked()

	go t.drainLoop()
	return t
}

func (t *Terminal) applyDefaultColorsLocked() {
	if !t.defaultFg.IsDefault() {
		t.emu.SetDefaultForegroundColor(toStdColor(t.defaultFg))
	}
	if !t.defaultBg.IsDefault() {
		t.emu.SetDefaultBackgroundColor(toStdColor(t.defaultBg))
	}
	if !t.defaultCur.IsDefault() {
		t.emu.SetDefaultCursorColor(toStdColor(t.defaultCur))
	}
}

func (t *Terminal) wireCallbacksLocked() {
	t.emu.SetCallbacks(cvt.Callbacks{
		Bell: func() {
			if fn := t.cb.OnBell; fn != nil {
				t.pendingEvents = append(t.pendingEvents, fn)
			}
		},
		Title: func(title string) {
			t.title = title
			if fn := t.cb.OnTitle; fn != nil {
				v := title
				t.pendingEvents = append(t.pendingEvents, func() { fn(v) })
			}
		},
		IconName: func(name string) {
			t.iconName = name
			if fn := t.cb.OnIconName; fn != nil {
				v := name
				t.pendingEvents = append(t.pendingEvents, func() { fn(v) })
			}
		},
		WorkingDirectory: func(raw string) {
			t.rawCWD = raw
			decoded := ParseOSC7(raw)
			t.cwd = decoded
			if fn := t.cb.OnCWD; fn != nil {
				v := decoded
				t.pendingEvents = append(t.pendingEvents, func() { fn(v) })
			}
		},
		AltScreen: func(alt bool) {
			t.markAllRowsDirtyLocked()
			if fn := t.cb.OnAltScreen; fn != nil {
				v := alt
				t.pendingEvents = append(t.pendingEvents, func() { fn(v) })
			}
		},
		CursorStyle: func(style cvt.CursorStyle, blink bool) {
			s := fromCVTCursorStyle(style)
			if fn := t.cb.OnCursorStyle; fn != nil {
				b := blink
				t.pendingEvents = append(t.pendingEvents, func() { fn(s, b) })
			}
		},
		CursorVisibility: func(visible bool) {
			if fn := t.cb.OnCursorVisibility; fn != nil {
				v := visible
				t.pendingEvents = append(t.pendingEvents, func() { fn(v) })
			}
		},
		ForegroundColor: func(c color.Color) {
			t.oscFg = t.normalizeOSCColor(c, t.defaultFg, color.White)
			t.markAllRowsDirtyLocked()
			if fn := t.cb.OnColorChange; fn != nil {
				t.pendingEvents = append(t.pendingEvents, fn)
			}
		},
		BackgroundColor: func(c color.Color) {
			t.oscBg = t.normalizeOSCColor(c, t.defaultBg, color.Black)
			t.markAllRowsDirtyLocked()
			if fn := t.cb.OnColorChange; fn != nil {
				t.pendingEvents = append(t.pendingEvents, fn)
			}
		},
		CursorColor: func(c color.Color) {
			t.oscCur = t.normalizeOSCColor(c, t.defaultCur, color.White)
			if fn := t.cb.OnColorChange; fn != nil {
				t.pendingEvents = append(t.pendingEvents, fn)
			}
		},
		WriteClipboard: func(selection byte, data []byte) {
			if t.noClipboardWrite {
				return
			}
			if fn := t.cb.OnClipboardWrite; fn != nil {
				cp := append([]byte(nil), data...)
				sel := selection
				t.pendingEvents = append(t.pendingEvents, func() { fn(sel, cp) })
			}
		},
		ReadClipboard: func(selection byte) ([]byte, bool) {
			if t.clipboardReadPolicy == ClipboardDeny || t.cb.OnClipboardRead == nil {
				return nil, false
			}
			return t.cb.OnClipboardRead(selection)
		},
		Notify: func(title, body string) {
			if fn := t.cb.OnNotify; fn != nil {
				ti, bo := title, body
				t.pendingEvents = append(t.pendingEvents, func() { fn(ti, bo) })
			}
		},
		Progress: func(state, pct int) {
			p := Progress{State: ProgressState(state), Percent: pct}
			t.progress = p
			if fn := t.cb.OnProgress; fn != nil {
				t.pendingEvents = append(t.pendingEvents, func() { fn(p) })
			}
		},
		SemanticPrompt: func(mark cvt.PromptMark, exitCode int) {
			pm := PromptMark(mark)
			prevStatus := t.shellStatus
			prevExit := t.lastExitCode
			prevHasExit := t.hasExitCode

			switch pm {
			case PromptStart:
				t.shellStatus = ShellIdle
				t.hasCommandStart = false
			case CommandStart:
				t.shellStatus = ShellIdle
				pos := t.emu.CursorPosition()
				t.commandStartPos = Pos{Col: pos.X, Row: pos.Y}
				t.hasCommandStart = true
			case OutputStart:
				t.shellStatus = ShellRunning
				t.hasCommandStart = false
			case CommandEnd:
				t.shellStatus = ShellIdle
				t.hasCommandStart = false
				if exitCode >= 0 {
					t.lastExitCode = exitCode
					t.hasExitCode = true
				}
			}
			if fn := t.cb.OnPromptMark; fn != nil {
				ec := exitCode
				t.pendingEvents = append(t.pendingEvents, func() { fn(pm, ec) })
			}
			if fn := t.cb.OnShellStatus; fn != nil && (t.shellStatus != prevStatus || t.lastExitCode != prevExit || t.hasExitCode != prevHasExit) {
				st, ec := t.shellStatus, t.lastExitCode
				if !t.hasExitCode {
					ec = -1
				}
				t.pendingEvents = append(t.pendingEvents, func() { fn(st, ec) })
			}
		},
		EnableMode: func(mode ansi.Mode) {
			t.applyModeLocked(mode, true)
		},
		DisableMode: func(mode ansi.Mode) {
			t.applyModeLocked(mode, false)
		},
	})
}

func (t *Terminal) normalizeOSCColor(c color.Color, configuredDefault Color, cvtFallback color.Color) Color {
	if c == nil {
		return DefaultColor()
	}
	got := fromUVColor(c)
	if !configuredDefault.IsDefault() {
		if got == configuredDefault {
			return DefaultColor()
		}
		return got
	}
	if got == fromUVColor(cvtFallback) {
		return DefaultColor()
	}
	return got
}

func (t *Terminal) applyModeLocked(mode ansi.Mode, enabled bool) {
	switch mode {
	case ansi.ModeBracketedPaste:
		t.modes.BracketedPaste = enabled
	case ansi.ModeFocusEvent:
		t.modes.FocusEvents = enabled
	case ansi.ModeCursorKeys:
		t.modes.AppCursorKeys = enabled
	case ansi.ModeNumericKeypad:
		t.modes.AppKeypad = enabled
	case ansi.ModeMouseX10:
		t.modes.MouseX10 = enabled
	case ansi.ModeMouseNormal:
		t.modes.MouseNormal = enabled
	case ansi.ModeMouseButtonEvent:
		t.modes.MouseButton = enabled
	case ansi.ModeMouseAnyEvent:
		t.modes.MouseAny = enabled
	case ansi.ModeMouseExtSgr:
		t.modes.MouseSGR = enabled
	case ansi.ModeMouseExtSgrPixel:
		t.modes.MouseSGRPixel = enabled
	case ansi.DECMode(1007):
		t.modes.AlternateScroll = enabled
	case ansi.ModeSynchronizedOutput:
		wasSync := t.modes.SynchronizedOutput
		t.modes.SynchronizedOutput = enabled
		if wasSync && !enabled {
			t.markAllRowsDirtyLocked()
		}
	case ansi.ModeAutoWrap:
		t.modes.AutoWrap = enabled
	case ansi.ModeOrigin:
		t.modes.Origin = enabled
	case ansi.ModeInsertReplace:
		t.modes.Insert = enabled
	case ansi.ModeLineFeedNewLine:
		t.modes.LineFeedNewLine = enabled
	case ansi.ModeLightDark:
		t.modes.LightDark = enabled
	}
}

func (t *Terminal) drainLoop() {
	defer close(t.drainDone)
	var buf [4096]byte
	for {
		n, err := t.emu.Read(buf[:])
		if n > 0 {
			chunk := buf[:n]
			if bytes.Equal(chunk, pipeFlushMagic) {
				t.flushAck <- struct{}{}
			} else {
				t.respMu.Lock()
				if t.capturing {
					t.captureBuf = append(t.captureBuf, chunk...)
				} else {
					t.appendRespLocked(chunk)
				}
				t.respMu.Unlock()
			}
		}
		if err != nil {
			t.respMu.Lock()
			t.respClosed = true
			t.respCond.Broadcast()
			t.respMu.Unlock()
			return
		}
	}
}

func (t *Terminal) appendRespLocked(p []byte) {
	if len(p) == 0 {
		return
	}
	if len(t.respBuf)+len(p) > maxRespBufBytes {
		excess := len(t.respBuf) + len(p) - maxRespBufBytes
		if excess >= len(t.respBuf) {
			t.respBuf = t.respBuf[:0]
			if len(p) > maxRespBufBytes {
				p = p[len(p)-maxRespBufBytes:]
			}
		} else {
			copy(t.respBuf, t.respBuf[excess:])
			t.respBuf = t.respBuf[:len(t.respBuf)-excess]
		}
	}
	t.respBuf = append(t.respBuf, p...)
	t.respCond.Signal()
}

func (t *Terminal) syncPipeLocked() bool {
	if t.closed.Load() {
		return false
	}
	if _, err := t.emu.InputPipe().Write(pipeFlushMagic); err != nil {
		return false
	}
	select {
	case <-t.flushAck:
		return true
	case <-t.drainDone:
		return false
	}
}

func (t *Terminal) dispatchEvents(events []func()) {
	for _, fn := range events {
		fn()
	}
}

func (t *Terminal) takeEventsLocked() []func() {
	if len(t.pendingEvents) == 0 {
		return nil
	}
	ev := t.pendingEvents
	t.pendingEvents = nil
	return ev
}

func (t *Terminal) markAllRowsDirtyLocked() {
	for i := range t.rowGens {
		t.rowGens[i] = t.gen
	}
}

func (t *Terminal) clearTouchedLocked() {
	touched := t.emu.Touched()
	for i := range touched {
		touched[i] = nil
	}
}

// Write processes VT/ANSI bytes produced by the attached program or PTY.
func (t *Terminal) Write(p []byte) (int, error) {
	if t.closed.Load() {
		return 0, io.ErrClosedPipe
	}
	if len(p) == 0 {
		return 0, nil
	}

	t.mu.Lock()
	if t.closed.Load() {
		t.mu.Unlock()
		return 0, io.ErrClosedPipe
	}
	prevOffset := t.emu.ScrollOffset()
	prevAlt := t.emu.IsAltScreen()

	t.gen++
	n, err := t.emu.Write(p)

	if prevOffset > 0 || t.emu.ScrollOffset() > 0 || t.emu.IsAltScreen() != prevAlt {
		t.markAllRowsDirtyLocked()
		t.clearTouchedLocked()
	} else {
		touched := t.emu.Touched()
		if touched == nil || len(touched) < t.rows {
			t.markAllRowsDirtyLocked()
			t.clearTouchedLocked()
		} else {
			for y := 0; y < t.rows; y++ {
				if touched[y] != nil {
					t.rowGens[y] = t.gen
					touched[y] = nil
				}
			}
		}
	}

	// Sync OSC 4/104 palette overrides only if the chunk contained an OSC introducer.
	if bytes.Contains(p, []byte("\x1b]")) || bytes.IndexByte(p, 0x9d) >= 0 {
		t.syncPaletteOverridesLocked()
	}

	events := t.takeEventsLocked()
	t.mu.Unlock()

	t.dispatchEvents(events)
	return n, err
}

func (t *Terminal) syncPaletteOverridesLocked() {
	var overrides map[uint8]Color
	for i := 0; i < 256; i++ {
		c := t.emu.IndexedColor(i)
		if _, isDefault := c.(ansi.IndexedColor); isDefault {
			continue
		}
		if overrides == nil {
			overrides = make(map[uint8]Color)
		}
		overrides[uint8(i)] = fromUVColor(c)
	}
	if !maps.Equal(t.paletteOverrides, overrides) {
		t.paletteOverrides = overrides
		t.markAllRowsDirtyLocked()
		if fn := t.cb.OnColorChange; fn != nil {
			t.pendingEvents = append(t.pendingEvents, fn)
		}
	}
}

// Read returns emulator-generated responses (e.g. DSR cursor reports, DA1/DA2,
// OSC 10/11/52 query replies) or input written via SendKey/SendMouse/SendText.
func (t *Terminal) Read(p []byte) (int, error) {
	return t.ReadContext(context.Background(), p)
}

// ReadContext behaves like Read but unblocks immediately with ctx.Err() if ctx
// is canceled before any response bytes arrive.
func (t *Terminal) ReadContext(ctx context.Context, p []byte) (int, error) {
	if err := ctx.Err(); err != nil {
		return 0, err
	}
	stop := context.AfterFunc(ctx, func() {
		t.respMu.Lock()
		t.respCond.Broadcast()
		t.respMu.Unlock()
	})
	defer stop()

	t.respMu.Lock()
	defer t.respMu.Unlock()

	for len(t.respBuf) == 0 && !t.respClosed && ctx.Err() == nil {
		t.respCond.Wait()
	}
	if len(t.respBuf) == 0 {
		if err := ctx.Err(); err != nil {
			return 0, err
		}
		return 0, io.EOF
	}
	n := copy(p, t.respBuf)
	if n == len(t.respBuf) {
		t.respBuf = t.respBuf[:0]
	} else {
		copy(t.respBuf, t.respBuf[n:])
		t.respBuf = t.respBuf[:len(t.respBuf)-n]
	}
	return n, nil
}

// Close shuts down the terminal emulator and releases its internal drain goroutine.
func (t *Terminal) Close() error {
	if !t.closed.CompareAndSwap(false, true) {
		return nil
	}
	t.mu.Lock()
	err := t.emu.Close()
	t.mu.Unlock()

	<-t.drainDone

	t.respMu.Lock()
	t.respClosed = true
	t.respCond.Broadcast()
	t.respMu.Unlock()
	return err
}

// Resize resizes the terminal grid (reflowing the main screen and scrollback).
func (t *Terminal) Resize(cols, rows int) {
	if cols < 1 {
		cols = 1
	}
	if rows < 1 {
		rows = 1
	}

	t.mu.Lock()
	if t.closed.Load() || (cols == t.cols && rows == t.rows) {
		t.mu.Unlock()
		return
	}
	t.gen++
	t.cols = cols
	t.rows = rows
	t.emu.Resize(cols, rows)
	if cap(t.rowGens) >= rows {
		t.rowGens = t.rowGens[:rows]
	} else {
		t.rowGens = make([]uint64, rows)
	}
	t.markAllRowsDirtyLocked()
	events := t.takeEventsLocked()
	t.mu.Unlock()

	t.dispatchEvents(events)
}

// SetCellPixelSize updates pixel dimensions per cell reported to programs.
func (t *Terminal) SetCellPixelSize(width, height int) {
	if width <= 0 || height <= 0 {
		return
	}
	t.mu.Lock()
	if !t.closed.Load() {
		t.emu.SetCellSize(width, height)
	}
	t.mu.Unlock()
}

// Size returns the current grid dimensions in columns and rows.
func (t *Terminal) Size() (cols, rows int) {
	t.mu.RLock()
	cols, rows = t.cols, t.rows
	t.mu.RUnlock()
	return cols, rows
}

// Reset performs a full terminal reset (RIS).
func (t *Terminal) Reset() {
	if t.closed.Load() {
		return
	}
	t.mu.Lock()
	if t.closed.Load() {
		t.mu.Unlock()
		return
	}
	t.gen++
	_, _ = t.emu.WriteString("\x1bc")
	t.oscFg = DefaultColor()
	t.oscBg = DefaultColor()
	t.oscCur = DefaultColor()
	t.paletteOverrides = nil
	t.progress = Progress{}
	t.shellStatus = ShellUnknown
	t.lastExitCode = 0
	t.hasExitCode = false
	t.hasCommandStart = false
	t.markAllRowsDirtyLocked()
	t.clearTouchedLocked()
	events := t.takeEventsLocked()
	t.mu.Unlock()

	t.dispatchEvents(events)
}

// ClearScreen clears scrollback and all rows above the cursor on the main
// screen, moving the cursor's row to the top of the screen (matching Ghostty /
// Terminal.app Cmd+K behavior). It is a no-op on the alternate screen.
func (t *Terminal) ClearScreen() {
	if t.closed.Load() {
		return
	}
	t.mu.Lock()
	if t.closed.Load() || t.emu.IsAltScreen() {
		t.mu.Unlock()
		return
	}
	t.gen++
	t.emu.ClearScrollback()
	cur := t.emu.CursorPosition()
	if cur.Y > 0 {
		// Copy rows from cur.Y..rows-1 up to 0..rows-1-cur.Y, blank remaining rows.
		for dstY := 0; dstY < t.rows; dstY++ {
			srcY := dstY + cur.Y
			if srcY >= t.rows {
				for x := 0; x < t.cols; x++ {
					t.emu.SetCell(x, dstY, nil)
				}
				continue
			}
			for x := 0; x < t.cols; {
				c := t.emu.CellAt(x, srcY)
				if c == nil || c.Width == 0 {
					t.emu.SetCell(x, dstY, nil)
					x++
					continue
				}
				cp := *c
				t.emu.SetCell(x, dstY, &cp)
				x += max(cp.Width, 1)
			}
		}
		// Reposition cursor to (cur.X, 0) using CUP (1-based row;col).
		_, _ = t.emu.WriteString(fmt.Sprintf("\x1b[1;%dH", cur.X+1))
		if t.hasCommandStart {
			if t.commandStartPos.Row >= cur.Y {
				t.commandStartPos.Row -= cur.Y
			} else {
				t.hasCommandStart = false
			}
		}
	}
	t.markAllRowsDirtyLocked()
	t.clearTouchedLocked()
	events := t.takeEventsLocked()
	t.mu.Unlock()

	t.dispatchEvents(events)
}

// Generation returns the monotonic terminal state generation counter.
func (t *Terminal) Generation() uint64 {
	t.mu.RLock()
	g := t.gen
	t.mu.RUnlock()
	return g
}

// Snapshot allocates and returns a fresh immutable snapshot of the visible grid.
func (t *Terminal) Snapshot() *Snapshot {
	s := new(Snapshot)
	t.SnapshotInto(s)
	return s
}

// SnapshotInto updates dst in place with the current visible terminal state,
// reusing dst's slices and skipping rows whose per-row generation has not changed.
func (t *Terminal) SnapshotInto(dst *Snapshot) {
	if dst == nil {
		return
	}
	t.mu.RLock()
	defer t.mu.RUnlock()

	cols, rows := t.cols, t.rows
	scrollOffset := t.emu.ScrollOffset()
	scrollbackLen := t.emu.ScrollbackLen()

	sameGeometry := dst.Cols == cols && dst.Rows == rows && dst.ScrollOffset == scrollOffset
	if sameGeometry && dst.Gen == t.gen && len(dst.Cells) == cols*rows && len(dst.RowGens) == rows {
		return
	}

	total := cols * rows
	if cap(dst.Cells) >= total {
		dst.Cells = dst.Cells[:total]
	} else {
		dst.Cells = make([]Cell, total)
		sameGeometry = false
	}
	if cap(dst.RowGens) >= rows {
		dst.RowGens = dst.RowGens[:rows]
	} else {
		dst.RowGens = make([]uint64, rows)
		sameGeometry = false
	}

	for y := 0; y < rows; y++ {
		if sameGeometry && dst.RowGens[y] == t.rowGens[y] {
			continue
		}
		bufRow := y - scrollOffset
		rowOff := y * cols
		if bufRow < 0 {
			sbIdx := scrollbackLen + bufRow
			for x := 0; x < cols; x++ {
				dst.Cells[rowOff+x] = fromUVCell(t.emu.ScrollbackCellAt(x, sbIdx))
			}
		} else {
			for x := 0; x < cols; x++ {
				dst.Cells[rowOff+x] = fromUVCell(t.emu.CellAt(x, bufRow))
			}
		}
		dst.RowGens[y] = t.rowGens[y]
	}

	curPos := t.emu.CursorPosition()
	curStyle, curBlink := t.emu.CursorStyle()

	dst.Gen = t.gen
	dst.Cols = cols
	dst.Rows = rows
	dst.Cursor = CursorState{
		Col:     curPos.X,
		Row:     curPos.Y,
		Style:   fromCVTCursorStyle(curStyle),
		Visible: !t.emu.CursorHidden(),
		Blink:   curBlink,
		Color:   t.oscCur,
	}
	dst.AltScreen = t.emu.IsAltScreen()
	dst.ScrollbackLen = scrollbackLen
	dst.ScrollOffset = scrollOffset
	dst.Title = t.title
	dst.IconName = t.iconName
	dst.CWD = t.cwd
	dst.Modes = t.modes
	dst.DefaultFg = t.oscFg
	dst.DefaultBg = t.oscBg
	dst.DefaultCursor = t.oscCur
	dst.Progress = t.progress
	dst.ShellStatus = t.shellStatus
	dst.LastExitCode = t.lastExitCode
	dst.HasExitCode = t.hasExitCode

	if len(t.paletteOverrides) == 0 {
		dst.PaletteOverrides = nil
	} else {
		dst.PaletteOverrides = maps.Clone(t.paletteOverrides)
	}
}

// ScrollOffset returns how many lines the viewport is scrolled back (0 = live).
func (t *Terminal) ScrollOffset() int {
	t.mu.RLock()
	n := t.emu.ScrollOffset()
	t.mu.RUnlock()
	return n
}

// SetScrollOffset sets the viewport scrollback offset (clamped to [0, ScrollbackLen]).
func (t *Terminal) SetScrollOffset(lines int) {
	t.mu.Lock()
	prev := t.emu.ScrollOffset()
	t.emu.SetScrollOffset(lines)
	if t.emu.ScrollOffset() != prev {
		t.gen++
		t.markAllRowsDirtyLocked()
	}
	t.mu.Unlock()
}

// ScrollBy adjusts the viewport scrollback offset by delta lines (positive
// scrolls up into history, negative scrolls down toward the live screen).
func (t *Terminal) ScrollBy(delta int) {
	t.mu.Lock()
	prev := t.emu.ScrollOffset()
	t.emu.SetScrollOffset(prev + delta)
	if t.emu.ScrollOffset() != prev {
		t.gen++
		t.markAllRowsDirtyLocked()
	}
	t.mu.Unlock()
}

// ScrollToBottom resets the scrollback offset to 0 (live screen).
func (t *Terminal) ScrollToBottom() {
	t.SetScrollOffset(0)
}

// ScrollbackLen returns the number of lines currently held in scrollback.
func (t *Terminal) ScrollbackLen() int {
	t.mu.RLock()
	n := t.emu.ScrollbackLen()
	t.mu.RUnlock()
	return n
}

// SetScrollbackSize changes the maximum capacity of the scrollback ring buffer.
func (t *Terminal) SetScrollbackSize(maxLines int) {
	t.mu.Lock()
	if maxLines <= 0 {
		t.emu.ClearScrollback()
		t.emu.SetScrollbackSize(1)
		t.emu.Scrollback().SetSink(func(uv.Line) {})
	} else {
		t.emu.Scrollback().SetSink(nil)
		t.emu.SetScrollbackSize(maxLines)
	}
	t.gen++
	t.markAllRowsDirtyLocked()
	t.mu.Unlock()
}

// ClearScrollback empties the scrollback ring buffer.
func (t *Terminal) ClearScrollback() {
	t.mu.Lock()
	t.emu.ClearScrollback()
	t.gen++
	t.markAllRowsDirtyLocked()
	t.mu.Unlock()
}

// IsAltScreen reports whether the alternate screen buffer is active.
func (t *Terminal) IsAltScreen() bool {
	t.mu.RLock()
	alt := t.emu.IsAltScreen()
	t.mu.RUnlock()
	return alt
}

// Modes returns a snapshot of the active terminal modes.
func (t *Terminal) Modes() Modes {
	t.mu.RLock()
	m := t.modes
	t.mu.RUnlock()
	return m
}

// Title returns the latest OSC 0/2 window title.
func (t *Terminal) Title() string {
	t.mu.RLock()
	s := t.title
	t.mu.RUnlock()
	return s
}

// IconName returns the latest OSC 0/1 icon name.
func (t *Terminal) IconName() string {
	t.mu.RLock()
	s := t.iconName
	t.mu.RUnlock()
	return s
}

// CWD returns the decoded local path from the latest OSC 7 sequence.
func (t *Terminal) CWD() string {
	t.mu.RLock()
	s := t.cwd
	t.mu.RUnlock()
	return s
}

// Dir is an alias for CWD returning the decoded local working directory path.
func (t *Terminal) Dir() string { return t.CWD() }

// Cursor returns the current live cursor state.
func (t *Terminal) Cursor() CursorState {
	t.mu.RLock()
	pos := t.emu.CursorPosition()
	style, blink := t.emu.CursorStyle()
	cur := CursorState{
		Col:     pos.X,
		Row:     pos.Y,
		Style:   fromCVTCursorStyle(style),
		Visible: !t.emu.CursorHidden(),
		Blink:   blink,
		Color:   t.oscCur,
	}
	t.mu.RUnlock()
	return cur
}

// ShellStatus returns the OSC 133 shell execution state and last command exit code.
func (t *Terminal) ShellStatus() (status ShellStatus, lastExitCode int, hasExitCode bool) {
	t.mu.RLock()
	status, lastExitCode, hasExitCode = t.shellStatus, t.lastExitCode, t.hasExitCode
	t.mu.RUnlock()
	return status, lastExitCode, hasExitCode
}

// PromptMarks returns the unified buffer rows marked with the given OSC 133 mark,
// oldest first (negative for scrollback, >= 0 for screen).
func (t *Terminal) PromptMarks(mark PromptMark) []int {
	t.mu.RLock()
	rows := t.emu.Marks(cvt.PromptMark(mark))
	t.mu.RUnlock()
	return rows
}

// CommandStartPos returns the cursor position where the most recent OSC 133;B
// (command input start) occurred on the active prompt, if currently idle at a prompt.
func (t *Terminal) CommandStartPos() (Pos, bool) {
	t.mu.RLock()
	pos, ok := t.commandStartPos, t.hasCommandStart
	t.mu.RUnlock()
	return pos, ok
}

// PrevPromptRow returns the nearest PromptStart row strictly above fromBufRow.
func (t *Terminal) PrevPromptRow(fromBufRow int) (int, bool) {
	marks := t.PromptMarks(PromptStart)
	best := 0
	found := false
	for _, r := range marks {
		if r < fromBufRow {
			best = r
			found = true
		} else {
			break
		}
	}
	return best, found
}

// NextPromptRow returns the nearest PromptStart row strictly below fromBufRow.
func (t *Terminal) NextPromptRow(fromBufRow int) (int, bool) {
	marks := t.PromptMarks(PromptStart)
	for _, r := range marks {
		if r > fromBufRow {
			return r, true
		}
	}
	return 0, false
}

// Text extracts reading-order text between start and end (both inclusive),
// joining soft-wrapped rows and trimming trailing blank cells.
func (t *Terminal) Text(start, end Pos) string {
	t.mu.RLock()
	s := t.emu.Text(uv.Pos(start.Col, start.Row), uv.Pos(end.Col, end.Row))
	t.mu.RUnlock()
	return s
}

// TextWithOptions extracts reading-order text honoring ExtractOptions.
func (t *Terminal) TextWithOptions(start, end Pos, opts ExtractOptions) string {
	if !opts.VisibleOnly {
		return t.Text(start, end)
	}
	t.mu.RLock()
	defer t.mu.RUnlock()

	lo, hi := t.rowBoundsLocked()
	if lo > hi || t.cols <= 0 {
		return ""
	}
	start.Row = clampInt(start.Row, lo, hi)
	end.Row = clampInt(end.Row, lo, hi)
	start.Col = clampInt(start.Col, 0, t.cols-1)
	end.Col = clampInt(end.Col, 0, t.cols-1)
	if end.Compare(start) < 0 {
		start, end = end, start
	}

	var sb strings.Builder
	for row := start.Row; row <= end.Row; row++ {
		from, to := 0, t.cols-1
		if row == start.Row {
			from = start.Col
		}
		if row == end.Row {
			to = end.Col
		}
		cells := t.rowCellsLocked(row)
		line := extractRowRange(cells, from, to, true)
		sb.WriteString(strings.TrimRight(line, " "))
		if row < end.Row {
			sb.WriteByte('\n')
		}
	}
	return sb.String()
}

// BlockText extracts a rectangular column region from start to end (inclusive).
func (t *Terminal) BlockText(start, end Pos) string {
	return t.BlockTextWithOptions(start, end, ExtractOptions{})
}

// BlockTextWithOptions extracts a rectangular column region honoring ExtractOptions.
func (t *Terminal) BlockTextWithOptions(start, end Pos, opts ExtractOptions) string {
	t.mu.RLock()
	defer t.mu.RUnlock()

	lo, hi := t.rowBoundsLocked()
	if lo > hi || t.cols <= 0 {
		return ""
	}
	minRow := clampInt(min(start.Row, end.Row), lo, hi)
	maxRow := clampInt(max(start.Row, end.Row), lo, hi)
	minCol := clampInt(min(start.Col, end.Col), 0, t.cols-1)
	maxCol := clampInt(max(start.Col, end.Col), 0, t.cols-1)

	var sb strings.Builder
	for row := minRow; row <= maxRow; row++ {
		cells := t.rowCellsLocked(row)
		line := extractRowRange(cells, minCol, maxCol, opts.VisibleOnly)
		sb.WriteString(strings.TrimRight(line, " "))
		if row < maxRow {
			sb.WriteByte('\n')
		}
	}
	return sb.String()
}

// SelectedText returns the text covered by sel.
func (t *Terminal) SelectedText(sel Selection) string {
	return t.SelectedTextWithOptions(sel, ExtractOptions{})
}

// SelectedTextWithOptions returns the text covered by sel honoring ExtractOptions.
func (t *Terminal) SelectedTextWithOptions(sel Selection, opts ExtractOptions) string {
	if !sel.Active {
		return ""
	}
	start, end := sel.Normalized()
	switch sel.Mode {
	case SelectionBlock:
		return t.BlockTextWithOptions(start, end, opts)
	case SelectionLine:
		t.mu.RLock()
		cols := t.cols
		t.mu.RUnlock()
		if cols <= 0 {
			return ""
		}
		start.Col = 0
		end.Col = cols - 1
		return t.TextWithOptions(start, end, opts)
	default:
		return t.TextWithOptions(start, end, opts)
	}
}

// SelectAll returns a Selection spanning all available scrollback + screen rows
// (or the live screen when on the alternate screen).
func (t *Terminal) SelectAll() Selection {
	t.mu.RLock()
	lo, hi := t.rowBoundsLocked()
	cols := t.cols
	t.mu.RUnlock()
	if lo > hi || cols <= 0 {
		return Selection{}
	}
	return Selection{
		Active: true,
		Mode:   SelectionLine,
		Anchor: Pos{Col: 0, Row: lo},
		Focus:  Pos{Col: cols - 1, Row: hi},
	}
}

// WordBoundsAt returns the inclusive start and end positions of the word
// containing pos on its buffer row.
func (t *Terminal) WordBoundsAt(pos Pos) (start, end Pos, ok bool) {
	t.mu.RLock()
	defer t.mu.RUnlock()

	lo, hi := t.rowBoundsLocked()
	if pos.Row < lo || pos.Row > hi || pos.Col < 0 || pos.Col >= t.cols {
		return Pos{}, Pos{}, false
	}
	cells := t.rowCellsLocked(pos.Row)
	col := pos.Col
	if col > 0 && cells[col].Continuation {
		col--
	}
	targetClass := wordDelimiterClass(cells[col].Content)

	left := col
	for left > 0 {
		prev := left - 1
		if cells[prev].Continuation && prev > 0 {
			prev--
		}
		if wordDelimiterClass(cells[prev].Content) != targetClass {
			break
		}
		left = prev
	}

	right := col
	for right+1 < len(cells) {
		next := right + 1
		if cells[next].Continuation {
			right = next
			continue
		}
		if wordDelimiterClass(cells[next].Content) != targetClass {
			break
		}
		right = next
	}
	// Include trailing continuation cell if right is the lead of a wide char.
	for right+1 < len(cells) && cells[right+1].Continuation {
		right++
	}
	return Pos{Col: left, Row: pos.Row}, Pos{Col: right, Row: pos.Row}, true
}

// LineBoundsAt returns the inclusive start and end positions of bufRow.
func (t *Terminal) LineBoundsAt(bufRow int) (start, end Pos, ok bool) {
	t.mu.RLock()
	lo, hi := t.rowBoundsLocked()
	cols := t.cols
	t.mu.RUnlock()
	if bufRow < lo || bufRow > hi || cols <= 0 {
		return Pos{}, Pos{}, false
	}
	return Pos{Col: 0, Row: bufRow}, Pos{Col: cols - 1, Row: bufRow}, true
}

// Search searches scrollback and screen for query using opts, returning nil on
// empty query or invalid regex. Use SearchWithError to receive regex errors.
func (t *Terminal) Search(query string, opts SearchOptions) []Match {
	matches, _ := t.SearchWithError(query, opts)
	return matches
}

// SearchWithError searches scrollback and screen for query using opts.
func (t *Terminal) SearchWithError(query string, opts SearchOptions) ([]Match, error) {
	re, err := CompileSearch(query, opts)
	if err != nil || re == nil {
		return nil, err
	}

	t.mu.RLock()
	defer t.mu.RUnlock()

	raw := t.emu.Search(re)
	if len(raw) == 0 {
		return nil, nil
	}
	out := make([]Match, len(raw))
	for i, m := range raw {
		out[i] = Match{
			Start: Pos{Col: m.Start.X, Row: m.Start.Y},
			End:   Pos{Col: m.End.X, Row: m.End.Y},
			Text:  t.emu.Text(m.Start, m.End),
		}
	}
	return out, nil
}

// HyperlinkAt returns the clickable hyperlink (OSC 8, URL, file path, or custom
// provider) at pos.
func (t *Terminal) HyperlinkAt(pos Pos) (Hyperlink, bool) {
	span, ok := t.LinkAt(pos)
	if !ok {
		return Hyperlink{}, false
	}
	if span.Explicit {
		t.mu.RLock()
		c := t.cellAtBufPosLocked(pos)
		t.mu.RUnlock()
		if !c.Link.IsEmpty() {
			return c.Link, true
		}
	}
	return Hyperlink{URL: span.URL}, true
}

// LinkAt returns the full LinkSpan covering pos, if any.
func (t *Terminal) LinkAt(pos Pos) (LinkSpan, bool) {
	spans := t.DetectLinksInRow(pos.Row)
	for _, s := range spans {
		if pos.Col >= s.StartCol && pos.Col <= s.EndCol {
			return s, true
		}
	}
	return LinkSpan{}, false
}

// URLSpanAt is an alias for LinkAt.
func (t *Terminal) URLSpanAt(pos Pos) (URLSpan, bool) {
	return t.LinkAt(pos)
}

// DetectLinksInRow returns all explicit OSC 8 hyperlinks, auto-detected URLs,
// file paths, and custom provider links on bufRow.
func (t *Terminal) DetectLinksInRow(bufRow int) []LinkSpan {
	t.mu.RLock()
	lo, hi := t.rowBoundsLocked()
	if bufRow < lo || bufRow > hi {
		t.mu.RUnlock()
		return nil
	}
	cells := t.rowCellsLocked(bufRow)
	provider := t.linkProvider
	t.mu.RUnlock()
	return detectLinksInCells(bufRow, cells, provider)
}

// DetectURLsInRow is an alias for DetectLinksInRow.
func (t *Terminal) DetectURLsInRow(bufRow int) []URLSpan {
	return t.DetectLinksInRow(bufRow)
}

// EncodeKey encodes ev according to the current terminal modes (xterm,
// modifyOtherKeys, application cursor/keypad keys, Kitty keyboard protocol)
// without queuing bytes into Terminal.Read.
func (t *Terminal) EncodeKey(ev KeyEvent) []byte {
	t.mu.Lock()
	defer t.mu.Unlock()
	if !t.syncPipeLocked() {
		return nil
	}
	t.respMu.Lock()
	t.capturing = true
	t.captureBuf = t.captureBuf[:0]
	t.respMu.Unlock()

	t.emu.SendKey(toUVKeyEvent(ev))

	t.syncPipeLocked()
	t.respMu.Lock()
	out := append([]byte(nil), t.captureBuf...)
	t.capturing = false
	t.captureBuf = t.captureBuf[:0]
	t.respMu.Unlock()
	return out
}

// EncodeMouse encodes ev according to the active mouse tracking and coordinate
// encoding modes (X10, Normal, Button, Any, SGR 1006, SGR-Pixel 1016, and
// Alternate Scroll ?1007) without queuing bytes into Terminal.Read.
func (t *Terminal) EncodeMouse(ev MouseEvent) []byte {
	t.mu.Lock()
	defer t.mu.Unlock()
	if !t.syncPipeLocked() {
		return nil
	}
	t.respMu.Lock()
	t.capturing = true
	t.captureBuf = t.captureBuf[:0]
	t.respMu.Unlock()

	t.emu.SendMouse(toUVMouseEvent(ev))

	t.syncPipeLocked()
	t.respMu.Lock()
	out := append([]byte(nil), t.captureBuf...)
	t.capturing = false
	t.captureBuf = t.captureBuf[:0]
	t.respMu.Unlock()
	return out
}

// EncodePaste encodes text for pasting, wrapping it with bracketed paste
// markers when DEC mode 2004 is enabled.
func (t *Terminal) EncodePaste(text string) []byte {
	if text == "" {
		return nil
	}
	t.mu.RLock()
	bracketed := t.modes.BracketedPaste
	t.mu.RUnlock()
	if bracketed {
		b := make([]byte, 0, len(ansi.BracketedPasteStart)+len(text)+len(ansi.BracketedPasteEnd))
		b = append(b, ansi.BracketedPasteStart...)
		b = append(b, text...)
		b = append(b, ansi.BracketedPasteEnd...)
		return b
	}
	return []byte(text)
}

// EncodeFocus encodes a focus-in or focus-out report when DEC mode 1004 is enabled.
func (t *Terminal) EncodeFocus(focused bool) []byte {
	t.mu.RLock()
	enabled := t.modes.FocusEvents
	t.mu.RUnlock()
	if !enabled {
		return nil
	}
	if focused {
		return []byte(ansi.Focus)
	}
	return []byte(ansi.Blur)
}

// SendKey encodes ev and queues it to be read via Terminal.Read.
func (t *Terminal) SendKey(ev KeyEvent) {
	if seq := t.EncodeKey(ev); len(seq) > 0 {
		t.respMu.Lock()
		if !t.respClosed {
			t.appendRespLocked(seq)
		}
		t.respMu.Unlock()
	}
}

// SendMouse encodes ev and queues it to be read via Terminal.Read.
func (t *Terminal) SendMouse(ev MouseEvent) {
	if seq := t.EncodeMouse(ev); len(seq) > 0 {
		t.respMu.Lock()
		if !t.respClosed {
			t.appendRespLocked(seq)
		}
		t.respMu.Unlock()
	}
}

// SendText queues literal UTF-8 text to be read via Terminal.Read.
func (t *Terminal) SendText(text string) {
	if text == "" {
		return
	}
	t.respMu.Lock()
	if !t.respClosed {
		t.appendRespLocked([]byte(text))
	}
	t.respMu.Unlock()
}

// Paste encodes text (honoring bracketed paste mode) and queues it via Terminal.Read.
func (t *Terminal) Paste(text string) {
	if seq := t.EncodePaste(text); len(seq) > 0 {
		t.respMu.Lock()
		if !t.respClosed {
			t.appendRespLocked(seq)
		}
		t.respMu.Unlock()
	}
}

// Focus queues a focus-in sequence when DEC mode 1004 is enabled.
func (t *Terminal) Focus() {
	if seq := t.EncodeFocus(true); len(seq) > 0 {
		t.respMu.Lock()
		if !t.respClosed {
			t.appendRespLocked(seq)
		}
		t.respMu.Unlock()
	}
}

// Blur queues a focus-out sequence when DEC mode 1004 is enabled.
func (t *Terminal) Blur() {
	if seq := t.EncodeFocus(false); len(seq) > 0 {
		t.respMu.Lock()
		if !t.respClosed {
			t.appendRespLocked(seq)
		}
		t.respMu.Unlock()
	}
}

// SetCallbacks replaces the terminal's OSC/event callbacks.
func (t *Terminal) SetCallbacks(cb Callbacks) {
	t.mu.Lock()
	t.cb = cb
	t.wireCallbacksLocked()
	t.mu.Unlock()
}

// SetClipboardPolicy updates OSC 52 read/write clipboard policy.
func (t *Terminal) SetClipboardPolicy(readPolicy ClipboardPolicy, noWrite bool) {
	t.mu.Lock()
	t.clipboardReadPolicy = readPolicy
	t.noClipboardWrite = noWrite
	t.mu.Unlock()
}

// SetLinkProvider sets an optional custom link detection hook.
func (t *Terminal) SetLinkProvider(provider LinkProvider) {
	t.mu.Lock()
	t.linkProvider = provider
	t.mu.Unlock()
}

// SetDefaultColors updates the default foreground, background, and cursor
// colors reported to OSC 10/11/12 queries and light/dark mode notifications.
func (t *Terminal) SetDefaultColors(fg, bg, cursor Color) {
	t.mu.Lock()
	t.defaultFg = fg
	t.defaultBg = bg
	t.defaultCur = cursor
	t.applyDefaultColorsLocked()
	t.gen++
	t.markAllRowsDirtyLocked()
	t.mu.Unlock()
}

func (t *Terminal) rowBoundsLocked() (lo, hi int) {
	hi = t.rows - 1
	if !t.emu.IsAltScreen() {
		lo = -t.emu.ScrollbackLen()
	}
	return lo, hi
}

func (t *Terminal) cellAtBufPosLocked(pos Pos) Cell {
	if pos.Row < 0 {
		sbIdx := t.emu.ScrollbackLen() + pos.Row
		return fromUVCell(t.emu.ScrollbackCellAt(pos.Col, sbIdx))
	}
	return fromUVCell(t.emu.CellAt(pos.Col, pos.Row))
}

func (t *Terminal) rowCellsLocked(bufRow int) []Cell {
	cells := make([]Cell, t.cols)
	if bufRow < 0 {
		sbIdx := t.emu.ScrollbackLen() + bufRow
		for x := 0; x < t.cols; x++ {
			cells[x] = fromUVCell(t.emu.ScrollbackCellAt(x, sbIdx))
		}
		return cells
	}
	for x := 0; x < t.cols; x++ {
		cells[x] = fromUVCell(t.emu.CellAt(x, bufRow))
	}
	return cells
}

func extractRowRange(cells []Cell, from, to int, visibleOnly bool) string {
	if len(cells) == 0 || from > to {
		return ""
	}
	from = clampInt(from, 0, len(cells)-1)
	to = clampInt(to, 0, len(cells)-1)
	if from > 0 && cells[from].Continuation {
		from--
	}
	var sb strings.Builder
	for i := from; i <= to; i++ {
		c := cells[i]
		if c.Continuation {
			continue
		}
		if visibleOnly && c.Style.Has(AttrHidden) {
			sb.WriteByte(' ')
			continue
		}
		if c.Content == "" {
			sb.WriteByte(' ')
		} else {
			sb.WriteString(c.Content)
		}
	}
	return sb.String()
}

func clampInt(v, lo, hi int) int {
	if v < lo {
		return lo
	}
	if v > hi {
		return hi
	}
	return v
}

func fromUVCell(c *uv.Cell) Cell {
	if c == nil {
		return Cell{Content: " ", Width: 1}
	}
	if c.Width == 0 {
		if c.Content == "" {
			return Cell{Continuation: true}
		}
	}
	content := c.Content
	width := uint8(max(c.Width, 0))
	if content == "" && width > 0 {
		content = " "
	}
	return Cell{
		Content: content,
		Style: Style{
			Fg:             fromUVColor(c.Style.Fg),
			Bg:             fromUVColor(c.Style.Bg),
			UnderlineColor: fromUVColor(c.Style.UnderlineColor),
			Underline:      fromUVUnderline(c.Style.Underline),
			Attrs:          fromUVAttrs(c.Style.Attrs),
		},
		Link: Hyperlink{
			URL:    c.Link.URL,
			Params: c.Link.Params,
		},
		Width: width,
	}
}

func fromUVColor(c color.Color) Color {
	if c == nil {
		return DefaultColor()
	}
	switch v := c.(type) {
	case ansi.BasicColor:
		return Color{Kind: ColorIndexed, Index: uint8(v)}
	case ansi.IndexedColor:
		return Color{Kind: ColorIndexed, Index: uint8(v)}
	case ansi.RGBColor:
		return Color{Kind: ColorRGB, R: v.R, G: v.G, B: v.B}
	case color.RGBA:
		return Color{Kind: ColorRGB, R: v.R, G: v.G, B: v.B}
	case color.NRGBA:
		return Color{Kind: ColorRGB, R: v.R, G: v.G, B: v.B}
	default:
		r, g, b, _ := c.RGBA()
		return Color{Kind: ColorRGB, R: uint8(r >> 8), G: uint8(g >> 8), B: uint8(b >> 8)}
	}
}

func toStdColor(c Color) color.Color {
	switch c.Kind {
	case ColorRGB:
		return color.RGBA{R: c.R, G: c.G, B: c.B, A: 0xff}
	case ColorIndexed:
		r, g, b := ANSI256RGB(c.Index)
		return color.RGBA{R: r, G: g, B: b, A: 0xff}
	default:
		return nil
	}
}

func fromUVAttrs(a uint8) Attr {
	var out Attr
	if a&uv.AttrBold != 0 {
		out |= AttrBold
	}
	if a&uv.AttrFaint != 0 {
		out |= AttrFaint
	}
	if a&uv.AttrItalic != 0 {
		out |= AttrItalic
	}
	if a&uv.AttrBlink != 0 {
		out |= AttrBlink
	}
	if a&uv.AttrRapidBlink != 0 {
		out |= AttrRapidBlink
	}
	if a&uv.AttrReverse != 0 {
		out |= AttrInverse
	}
	if a&uv.AttrConceal != 0 {
		out |= AttrHidden
	}
	if a&uv.AttrStrikethrough != 0 {
		out |= AttrStrikethrough
	}
	return out
}

func fromUVUnderline(u uv.Underline) UnderlineStyle {
	switch u {
	case uv.UnderlineSingle:
		return UnderlineSingle
	case uv.UnderlineDouble:
		return UnderlineDouble
	case uv.UnderlineCurly:
		return UnderlineCurly
	case uv.UnderlineDotted:
		return UnderlineDotted
	case uv.UnderlineDashed:
		return UnderlineDashed
	default:
		return UnderlineNone
	}
}

func fromCVTCursorStyle(s cvt.CursorStyle) CursorStyle {
	switch s {
	case cvt.CursorUnderline:
		return CursorUnderline
	case cvt.CursorBar:
		return CursorBar
	default:
		return CursorBlock
	}
}

func toUVMod(m Mod) uv.KeyMod {
	var out uv.KeyMod
	if m.Has(ModShift) {
		out |= uv.ModShift
	}
	if m.Has(ModAlt) {
		out |= uv.ModAlt
	}
	if m.Has(ModCtrl) {
		out |= uv.ModCtrl
	}
	if m.Has(ModMeta) {
		out |= uv.ModMeta
	}
	if m.Has(ModSuper) {
		out |= uv.ModSuper
	}
	if m.Has(ModHyper) {
		out |= uv.ModHyper
	}
	if m.Has(ModCapsLock) {
		out |= uv.ModCapsLock
	}
	if m.Has(ModNumLock) {
		out |= uv.ModNumLock
	}
	if m.Has(ModScrollLock) {
		out |= uv.ModScrollLock
	}
	return out
}

func toUVKeyCode(code KeyCode) rune {
	switch code {
	case KeyBackspace:
		return cvt.KeyBackspace
	case KeyTab:
		return cvt.KeyTab
	case KeyEnter:
		return cvt.KeyEnter
	case KeyEscape:
		return cvt.KeyEscape
	case KeySpace:
		return cvt.KeySpace
	case KeyUp:
		return cvt.KeyUp
	case KeyDown:
		return cvt.KeyDown
	case KeyRight:
		return cvt.KeyRight
	case KeyLeft:
		return cvt.KeyLeft
	case KeyBegin:
		return cvt.KeyBegin
	case KeyHome:
		return cvt.KeyHome
	case KeyEnd:
		return cvt.KeyEnd
	case KeyPgUp:
		return cvt.KeyPgUp
	case KeyPgDown:
		return cvt.KeyPgDown
	case KeyInsert:
		return cvt.KeyInsert
	case KeyDelete:
		return cvt.KeyDelete
	case KeyF1:
		return cvt.KeyF1
	case KeyF2:
		return cvt.KeyF2
	case KeyF3:
		return cvt.KeyF3
	case KeyF4:
		return cvt.KeyF4
	case KeyF5:
		return cvt.KeyF5
	case KeyF6:
		return cvt.KeyF6
	case KeyF7:
		return cvt.KeyF7
	case KeyF8:
		return cvt.KeyF8
	case KeyF9:
		return cvt.KeyF9
	case KeyF10:
		return cvt.KeyF10
	case KeyF11:
		return cvt.KeyF11
	case KeyF12:
		return cvt.KeyF12
	case KeyF13:
		return cvt.KeyF13
	case KeyF14:
		return cvt.KeyF14
	case KeyF15:
		return cvt.KeyF15
	case KeyF16:
		return cvt.KeyF16
	case KeyF17:
		return cvt.KeyF17
	case KeyF18:
		return cvt.KeyF18
	case KeyF19:
		return cvt.KeyF19
	case KeyF20:
		return cvt.KeyF20
	case KeyF21:
		return cvt.KeyF21
	case KeyF22:
		return cvt.KeyF22
	case KeyF23:
		return cvt.KeyF23
	case KeyF24:
		return cvt.KeyF24
	case KeyKp0:
		return cvt.KeyKp0
	case KeyKp1:
		return cvt.KeyKp1
	case KeyKp2:
		return cvt.KeyKp2
	case KeyKp3:
		return cvt.KeyKp3
	case KeyKp4:
		return cvt.KeyKp4
	case KeyKp5:
		return cvt.KeyKp5
	case KeyKp6:
		return cvt.KeyKp6
	case KeyKp7:
		return cvt.KeyKp7
	case KeyKp8:
		return cvt.KeyKp8
	case KeyKp9:
		return cvt.KeyKp9
	case KeyKpDecimal:
		return cvt.KeyKpDecimal
	case KeyKpDivide:
		return cvt.KeyKpDivide
	case KeyKpMultiply:
		return cvt.KeyKpMultiply
	case KeyKpMinus:
		return cvt.KeyKpMinus
	case KeyKpPlus:
		return cvt.KeyKpPlus
	case KeyKpEnter:
		return cvt.KeyKpEnter
	case KeyKpEqual:
		return cvt.KeyKpEqual
	case KeyKpComma:
		return cvt.KeyKpComma
	case KeyKpUp:
		return cvt.KeyKpUp
	case KeyKpDown:
		return cvt.KeyKpDown
	case KeyKpLeft:
		return cvt.KeyKpLeft
	case KeyKpRight:
		return cvt.KeyKpRight
	case KeyKpPgUp:
		return cvt.KeyKpPgUp
	case KeyKpPgDown:
		return cvt.KeyKpPgDown
	case KeyKpHome:
		return cvt.KeyKpHome
	case KeyKpEnd:
		return cvt.KeyKpEnd
	case KeyKpInsert:
		return cvt.KeyKpInsert
	case KeyKpDelete:
		return cvt.KeyKpDelete
	case KeyKpBegin:
		return cvt.KeyKpBegin
	default:
		return rune(code)
	}
}

func toUVKeyEvent(ev KeyEvent) uv.KeyEvent {
	k := uv.Key{
		Code:        toUVKeyCode(ev.Code),
		Text:        ev.Text,
		Mod:         toUVMod(ev.Mod),
		ShiftedCode: ev.ShiftedCode,
		BaseCode:    ev.BaseCode,
		IsRepeat:    ev.Repeat,
	}
	if ev.Release {
		return uv.KeyReleaseEvent(k)
	}
	return uv.KeyPressEvent(k)
}

func toUVMouseButton(b MouseButton) cvt.MouseButton {
	switch b {
	case MouseLeft:
		return cvt.MouseLeft
	case MouseMiddle:
		return cvt.MouseMiddle
	case MouseRight:
		return cvt.MouseRight
	case MouseWheelUp:
		return cvt.MouseWheelUp
	case MouseWheelDown:
		return cvt.MouseWheelDown
	case MouseWheelLeft:
		return cvt.MouseWheelLeft
	case MouseWheelRight:
		return cvt.MouseWheelRight
	case MouseBackward:
		return cvt.MouseBackward
	case MouseForward:
		return cvt.MouseForward
	default:
		return cvt.MouseNone
	}
}

func toUVMouseEvent(ev MouseEvent) cvt.Mouse {
	m := uv.Mouse{
		X:      ev.Col,
		Y:      ev.Row,
		Button: toUVMouseButton(ev.Button),
		Mod:    toUVMod(ev.Mod),
	}
	switch ev.Action {
	case MouseRelease:
		return cvt.MouseRelease(m)
	case MouseMotion:
		return cvt.MouseMotion(m)
	case MouseWheel:
		return cvt.MouseWheel(m)
	default:
		return cvt.MouseClick(m)
	}
}
