package view

import (
	"math"
	"runtime"
	"sync"
	"sync/atomic"
	"time"

	"ekesti.dev/etch-terminal/pty"
	"ekesti.dev/etch-terminal/vt"
	"ekesti.dev/etch/gfx/geom"
	"ekesti.dev/etch/gfx/text"
	"ekesti.dev/etch/motion"
	"ekesti.dev/etch/sys/input"
	"ekesti.dev/etch/ui"
)

const (
	cursorBlinkInterval = 530 * time.Millisecond
	defaultTermPad      = float32(8)
	scrollbarWidth      = float32(8)
	scrollbarMinThumb   = float32(24)
)

// OptionAsAltMode configures how the macOS Option (Alt) key is interpreted.
type OptionAsAltMode uint8

const (
	// OptionAsAltNone keeps macOS Option producing composed characters unless
	// explicitly combined with other modifiers.
	OptionAsAltNone OptionAsAltMode = iota
	// OptionAsAltBoth treats both left and right Option keys as Meta/Alt (ESC prefix).
	OptionAsAltBoth
	// OptionAsAltLeft treats only the left Option key as Meta/Alt.
	OptionAsAltLeft
	// OptionAsAltRight treats only the right Option key as Meta/Alt.
	OptionAsAltRight
)

// RightClickAction configures what secondary (right) mouse clicks perform when
// the terminal application is not capturing mouse events.
type RightClickAction uint8

const (
	RightClickContextMenu RightClickAction = iota
	RightClickPaste
	RightClickCopy
	RightClickCopyOrPaste
	RightClickIgnore
)

// ScrollMultiplier tunes wheel and trackpad scrolling speed.
type ScrollMultiplier struct {
	// Discrete is lines scrolled per discrete mouse wheel notch (default 3).
	Discrete float32
	// Precision scales trackpad pixel deltas (default 1.0).
	Precision float32
}

// KeyAction identifies a built-in terminal shortcut action for Keybind.
type KeyAction uint8

const (
	ActionNone KeyAction = iota
	ActionCopy
	ActionPaste
	ActionSelectAll
	ActionClearScreen
	ActionOpenSearch
	ActionCloseSearch
	ActionFindNext
	ActionFindPrev
	ActionScrollPageUp
	ActionScrollPageDown
	ActionScrollLineUp
	ActionScrollLineDown
	ActionScrollTop
	ActionScrollBottom
	ActionPrevPrompt
	ActionNextPrompt
	ActionZoomIn
	ActionZoomOut
	ActionZoomReset
)

// Keybind maps a key+modifier chord to a built-in KeyAction or custom Handler.
// When Performable is true, if the action cannot perform (for example,
// ActionCopy with no active selection), the key falls through to the terminal.
type Keybind struct {
	Key         input.Key
	Mods        input.Modifiers
	Action      KeyAction
	Performable bool
	Handler     func() bool
}

// TerminalOpts configures the headless-first Etch Terminal widget.
// All fields have sensible zero-value defaults.
type TerminalOpts struct {
	Session             *pty.Session
	Controller          *TerminalController
	Theme               Theme
	Padding             ui.Edge
	HasPadding          bool
	DimUnfocused        float32 // 0 disables dimming; e.g. 0.78 dims content when unfocused
	ReadOnly            bool
	NoInputMethod       bool
	DisableCursorBlink  bool
	NoVisualBell        bool
	HideScrollbar       bool
	NoJumpToBottomOnKey bool
	OptionAsAlt         OptionAsAltMode
	CopyOnSelect        bool
	CopyVisibleOnly     bool
	MiddleClickPaste    bool
	RightClickAction    RightClickAction
	ScrollMultiplier    ScrollMultiplier
	DefaultOverlays     bool
	Label               string
	TestID              string

	// Clipboard overrides (default to Etch sys/clipboard when nil).
	ReadClipboard  func() string
	WriteClipboard func(string)

	// Input hooks and customizable keybinds.
	OnKey    func(ev *ui.InputEvent) bool
	Keybinds []Keybind

	// Terminal event callbacks.
	OnTitle       func(title string)
	OnCWD         func(cwd string)
	OnBell        func()
	OnNotify      func(title, body string)
	OnProgress    func(vt.Progress)
	OnShellStatus func(vt.ShellStatus, int)
	OnHyperlink   func(vt.LinkSpan)
	OnClipboard   func(selection byte, data []byte)
	OnPaste       func(text string) bool
	OnExit        func(pty.ExitStatus)
	OnSelection   func(selectedText string)
	OnResize      func(cols, rows int)
	OnZoom        func(delta float32)
	OnContextMenu func(pos vt.Pos, localX, localY float32)

	// Headless part renderers for overlays and custom scrollbars.
	RenderSearchBar   func(c *ui.Ctx, p *SearchBarParts)
	RenderContextMenu func(c *ui.Ctx, p *ContextMenuParts)
	RenderExitBanner  func(c *ui.Ctx, p *ExitBannerParts)
	RenderScrollbar   func(c *ui.Ctx, p *ScrollbarParts)
}

type cursorViewSnapshot struct {
	col       int
	viewRow   int
	visible   bool
	imeMarked bool
	style     vt.CursorStyle
	blink     bool
	color     vt.Color
	span      uint8
	content   string
	reset     uint64
}

type callbackBridge struct {
	eng           vt.Engine
	sess          *pty.Session
	onBell        func()
	onTitle       func(string)
	onCWD         func(string)
	onNotify      func(string, string)
	onProgress    func(vt.Progress)
	onShellStatus func(vt.ShellStatus, int)
	onClipboard   func(byte, []byte)
	onExit        func(pty.ExitStatus)
	readClipboard func() string
	writeClip     func(string)
	noVisualBell  bool
}

type termCtrl struct {
	eng         vt.Engine
	sess        *pty.Session
	fallbackEng vt.Engine
	opts        TerminalOpts
	theme       Theme
	ts          *text.System
	cache       *terminalRenderCache

	boundEng  vt.Engine
	boundSess *pty.Session

	rootRef   ui.Ref
	canvasRef ui.Ref

	// Scoped reactive channels — NEVER subscribed by parent scopes!
	cursorRev  ui.State[uint64]
	bellSeq    ui.State[uint64]
	overlayRev ui.State[uint64]

	cbMu sync.RWMutex
	cbs  callbackBridge

	// UI-thread-only snapshot reused with zero allocations via eng.SnapshotInto(&ctrl.snap).
	snap vt.Snapshot

	// Dedicated cursor snapshot & state guarded by cursorMu (safe from background Refresh).
	cursorMu      sync.Mutex
	cursorSnap    vt.Snapshot
	lastCursor    cursorViewSnapshot
	blinkResetSeq uint64
	imeMarked     atomic.Bool
	lastFocused   bool
	hasFocusState bool

	// Viewport and cell metrics in DIPs.
	viewportW float32
	viewportH float32
	charW     float32
	cellH     float32
	lastScale float32
	lastCols  int
	lastRows  int

	// Selection & pointer interaction state.
	sel            vt.Selection
	dragActive     bool
	dragAnchor     vt.Pos
	dragMode       vt.SelectionMode
	scrollbarDrag  bool
	scrollbarHover bool
	scrollFrac     float32
	mouseHeld      bool
	mouseBtn       vt.MouseButton
	lastMouseCol   int
	lastMouseRow   int

	// Link hover state.
	hoverLink       vt.LinkSpan
	hoverLinkActive bool
	hoverLinkMod    bool

	// Search state.
	searchOpen bool
	search     vt.SearchStatus
	searchErr  error
	searchGen  uint64

	// Context menu & exit banner state.
	ctxMenuOpen         bool
	ctxMenuX            float32
	ctxMenuY            float32
	ctxMenuPos          vt.Pos
	ctxMenuLink         vt.LinkSpan
	ctxMenuHasLink      bool
	exited              bool
	exitStatus          pty.ExitStatus
	exitBannerDismissed bool
	exitCallbackFired   bool

	// IME and accessibility adapters.
	ime    termIME
	access termAccess
}

func (ctrl *termCtrl) Dispose() {
	if ctrl.fallbackEng != nil {
		_ = ctrl.fallbackEng.Close()
		ctrl.fallbackEng = nil
	}
}

// SessionTerminal builds a Terminal widget bound to a live *pty.Session.
func SessionTerminal(c *ui.Ctx, sess *pty.Session, opts ...TerminalOpts) ui.Node {
	var o TerminalOpts
	if len(opts) > 0 {
		o = opts[0]
	}
	o.Session = sess
	var eng vt.Engine
	if sess != nil {
		eng = sess.Engine()
	}
	return Terminal(c, eng, o)
}

// Terminal builds a headless-first, GPU-accelerated Etch terminal widget bound
// to eng (or opts.Session.Engine() if eng is nil). Scrolling, cursor blinking,
// and visual bell flashes run with zero parent L2 rebuilds.
func Terminal(c *ui.Ctx, eng vt.Engine, opts ...TerminalOpts) ui.Node {
	var o TerminalOpts
	if len(opts) > 0 {
		o = opts[0]
	}

	ctrl := ui.Use[termCtrl](c)
	if eng == nil && o.Session != nil {
		eng = o.Session.Engine()
	}
	if eng == nil {
		if ctrl.fallbackEng == nil {
			ctrl.fallbackEng = vt.New(vt.Options{})
		}
		eng = ctrl.fallbackEng
	}

	dark := c.Env().Dark
	ctrl.init(eng, o, c.TextSystem(), dark)

	label := o.Label
	if label == "" {
		label = "Terminal"
	}

	defBg := ctrl.theme.Background
	ctrl.refreshSnapshot()
	_, defBg, _ = resolvedDefaultColors(&ctrl.snap, &ctrl.theme)

	root := ui.Box(c).
		Ref(&ctrl.rootRef).
		Clip(ui.ClipRect).
		Bg(defBg).
		Focusable().
		Cursor(input.CursorText).
		TextInput(ui.TextInputOpts{
			Client:        &ctrl.ime,
			Purpose:       input.TextPurposeMultiline,
			NoInputMethod: o.NoInputMethod,
		}).
		Access(ui.Access{
			Role:  input.RoleTextField,
			Label: label,
			States: func() input.AccessStates {
				var s input.AccessStates
				if o.ReadOnly {
					s |= input.AccessReadOnly
				}
				return s
			}(),
		}).
		AccessVirtual(&ctrl.access).
		Input(ctrl.buildInput()).
		OnLayout(func(bounds, _ geom.RectF) {
			ctrl.handleLayout(float32(bounds.W), float32(bounds.H))
		})
	if o.TestID != "" {
		root = root.TestID(o.TestID)
	}

	root.Body(func() {
		// Layer 1: Single-canvas terminal grid & scrollbar (0 L2 rebuilds on paint).
		ui.Box(c).
			Ref(&ctrl.canvasRef).
			Absolute().
			Inset(ui.Edge{}).
			PassThrough().
			Draw(func(cv *ui.Canvas, rect geom.RectF) {
				ctrl.paintViewport(cv, rect)
			})

		// Layer 2: Isolated L1 cursor scope (zero parent rebuilds; blink runs on ChannelBank).
		ui.Scope(c, func(c *ui.Ctx) {
			_ = ctrl.cursorRev.Get(c)
			focused := ctrl.rootRef.IsFocused(c)
			ctrl.syncFocusState(focused)
			ctrl.renderCursorLayer(c, focused)
		})

		// Layer 3: Isolated L1 visual bell flash overlay (one-shot GPU opacity fade).
		ui.Scope(c, func(c *ui.Ctx) {
			seq := ctrl.bellSeq.Get(c)
			if seq > 0 && !ctrl.opts.NoVisualBell && !c.Env().Preferences.ReduceMotion {
				flashCh := ui.Tween(c, true, 1, 0, motion.TweenSpec{
					Duration:  180 * time.Millisecond,
					CurveKind: motion.CurveBezier,
					Bezier:    [4]float32{0.16, 1, 0.3, 1},
				}, seq)
				ui.Box(c).
					Absolute().
					Inset(ui.Edge{}).
					PassThrough().
					Bg(ctrl.theme.BellFlash).
					Bind().
					Opacity(flashCh)
			}
		})

		// Layer 4: Isolated interactive overlays (hovered link pointer target,
		// custom scrollbar, search bar, context menu, exit banner).
		ui.Scope(c, func(c *ui.Ctx) {
			_ = ctrl.overlayRev.Get(c)
			ctrl.renderHoverLinkHitbox(c)
			ctrl.renderOverlays(c)
		})
	})

	return root
}

func (ctrl *termCtrl) init(eng vt.Engine, o TerminalOpts, ts *text.System, dark bool) {
	if ctrl.cache == nil {
		ctrl.cache = newTerminalRenderCache()
		ctrl.ime.ctrl = ctrl
		ctrl.access.ctrl = ctrl
		ctrl.lastMouseCol = -1
		ctrl.lastMouseRow = -1
		ctrl.lastScale = 1
	}
	ctrl.eng = eng
	ctrl.sess = o.Session
	ctrl.opts = o
	ctrl.ts = ts
	ctrl.theme = resolveTheme(o.Theme, dark)
	if o.Controller != nil {
		o.Controller.bind(ctrl)
	}

	ctrl.charW, ctrl.cellH = ctrl.cache.syncMetrics(ts, ctrl.theme.Font)

	// Publish latest callbacks and engine/session handles atomically for background notifications.
	rebound := ctrl.boundEng != eng || ctrl.boundSess != o.Session
	ctrl.cbMu.Lock()
	ctrl.cbs = callbackBridge{
		eng:           eng,
		sess:          o.Session,
		onBell:        o.OnBell,
		onTitle:       o.OnTitle,
		onCWD:         o.OnCWD,
		onNotify:      o.OnNotify,
		onProgress:    o.OnProgress,
		onShellStatus: o.OnShellStatus,
		onClipboard:   o.OnClipboard,
		onExit:        o.OnExit,
		readClipboard: o.ReadClipboard,
		writeClip:     o.WriteClipboard,
		noVisualBell:  o.NoVisualBell,
	}
	if rebound {
		ctrl.exited = false
		ctrl.exitStatus = pty.ExitStatus{}
		ctrl.exitCallbackFired = false
	}
	ctrl.cbMu.Unlock()

	if rebound {
		ctrl.boundEng = eng
		ctrl.boundSess = o.Session
		ctrl.exitBannerDismissed = false
		ctrl.sel.Clear()
		ctrl.hoverLinkActive = false
		ctrl.hoverLinkMod = false
		ctrl.hoverLink = vt.LinkSpan{}
		ctrl.lastCols = 0
		ctrl.lastRows = 0
		ctrl.wireEngineCallbacks(eng)
		eng.SetDefaultColors(
			uiColorToVT(ctrl.theme.Foreground),
			uiColorToVT(ctrl.theme.Background),
			uiColorToVT(ctrl.theme.Cursor),
		)
		if ctrl.viewportW > 0 && ctrl.viewportH > 0 {
			ctrl.syncViewportGridSize(true, true)
		}
	}

	// Sync session exit status if already exited.
	ctrl.checkSessionExit()
}

func (ctrl *termCtrl) wireEngineCallbacks(eng vt.Engine) {
	if eng == nil {
		return
	}
	eng.SetCallbacks(vt.Callbacks{
		OnBell: func() {
			ctrl.triggerBell()
		},
		OnTitle: func(title string) {
			ctrl.cbMu.RLock()
			fn := ctrl.cbs.onTitle
			ctrl.cbMu.RUnlock()
			if fn != nil {
				fn(title)
			}
		},
		OnCWD: func(cwd string) {
			ctrl.cbMu.RLock()
			fn := ctrl.cbs.onCWD
			ctrl.cbMu.RUnlock()
			if fn != nil {
				fn(cwd)
			}
		},
		OnNotify: func(title, body string) {
			ctrl.cbMu.RLock()
			fn := ctrl.cbs.onNotify
			ctrl.cbMu.RUnlock()
			if fn != nil {
				fn(title, body)
			}
		},
		OnProgress: func(p vt.Progress) {
			ctrl.cbMu.RLock()
			fn := ctrl.cbs.onProgress
			ctrl.cbMu.RUnlock()
			if fn != nil {
				fn(p)
			}
		},
		OnShellStatus: func(status vt.ShellStatus, exitCode int) {
			ctrl.cbMu.RLock()
			fn := ctrl.cbs.onShellStatus
			ctrl.cbMu.RUnlock()
			if fn != nil {
				fn(status, exitCode)
			}
		},
		OnClipboardWrite: func(sel byte, data []byte) {
			ctrl.cbMu.RLock()
			onClip := ctrl.cbs.onClipboard
			writeClip := ctrl.cbs.writeClip
			ctrl.cbMu.RUnlock()
			if onClip != nil {
				onClip(sel, data)
				return
			}
			if writeClip != nil {
				writeClip(string(data))
			} else {
				safeWriteClipboard(string(data))
			}
		},
		OnClipboardRead: func(sel byte) ([]byte, bool) {
			ctrl.cbMu.RLock()
			readClip := ctrl.cbs.readClipboard
			ctrl.cbMu.RUnlock()
			if readClip != nil {
				return []byte(readClip()), true
			}
			return []byte(safeReadClipboard()), true
		},
		OnCursorStyle: func(vt.CursorStyle, bool) {
			ctrl.syncCursorState(false)
		},
		OnCursorVisibility: func(bool) {
			ctrl.syncCursorState(false)
		},
		OnColorChange: func() {
			ctrl.canvasRef.RequestDraw()
		},
		OnAltScreen: func(bool) {
			ctrl.canvasRef.RequestDraw()
			ctrl.syncCursorState(false)
		},
	})
}

func (ctrl *termCtrl) padding() ui.Edge {
	if ctrl.opts.HasPadding || ctrl.opts.Padding != (ui.Edge{}) {
		return ctrl.opts.Padding
	}
	return ui.Edge{Top: defaultTermPad, Right: defaultTermPad, Bottom: defaultTermPad, Left: defaultTermPad}
}

func (ctrl *termCtrl) gridOrigin() (x, y float32) {
	pad := ctrl.padding()
	return pad.Left, pad.Top
}

func (ctrl *termCtrl) refreshSnapshot() {
	if ctrl.eng == nil {
		return
	}
	ctrl.eng.SnapshotInto(&ctrl.snap)
}

func (ctrl *termCtrl) checkSessionExit() bool {
	ctrl.cbMu.RLock()
	sess := ctrl.cbs.sess
	ctrl.cbMu.RUnlock()
	if sess == nil {
		return false
	}
	st, ok := sess.ExitStatus()
	if !ok {
		return false
	}
	ctrl.cbMu.Lock()
	if ctrl.cbs.sess != sess || ctrl.exited {
		ctrl.cbMu.Unlock()
		return false
	}
	ctrl.exited = true
	ctrl.exitStatus = st
	var onExit func(pty.ExitStatus)
	if !ctrl.exitCallbackFired {
		ctrl.exitCallbackFired = true
		onExit = ctrl.cbs.onExit
	}
	ctrl.cbMu.Unlock()

	if onExit != nil {
		onExit(st)
	}
	return true
}

func (ctrl *termCtrl) exitSnapshot() (pty.ExitStatus, bool) {
	ctrl.cbMu.RLock()
	st, ok := ctrl.exitStatus, ctrl.exited
	ctrl.cbMu.RUnlock()
	return st, ok
}

func (ctrl *termCtrl) notifyEngineChanged() {
	ctrl.cbMu.RLock()
	eng := ctrl.cbs.eng
	ctrl.cbMu.RUnlock()
	if eng == nil {
		return
	}
	if ctrl.checkSessionExit() {
		ctrl.bumpOverlay()
	}
	ctrl.syncCursorState(false)
	ctrl.canvasRef.RequestDraw()
}

func (ctrl *termCtrl) triggerBell() {
	ctrl.cbMu.RLock()
	onBell := ctrl.cbs.onBell
	noVisual := ctrl.cbs.noVisualBell
	ctrl.cbMu.RUnlock()

	if !noVisual {
		ctrl.bellSeq.Update(func(n uint64) uint64 { return n + 1 })
	}
	if onBell != nil {
		onBell()
	}
}

func (ctrl *termCtrl) resetCursorBlink() {
	ctrl.syncCursorState(true)
}

func (ctrl *termCtrl) syncCursorState(forceReset bool) {
	ctrl.cbMu.RLock()
	eng := ctrl.cbs.eng
	ctrl.cbMu.RUnlock()
	if eng == nil {
		return
	}

	ctrl.cursorMu.Lock()
	eng.SnapshotInto(&ctrl.cursorSnap)
	col, viewRow, visible := ctrl.cursorSnap.VisibleCursor()
	cur := ctrl.cursorSnap.Cursor
	var cellSpan uint8 = 1
	var cellContent string
	if visible {
		cell := ctrl.cursorSnap.CellAt(col, viewRow)
		if cell.Width > 1 {
			cellSpan = cell.Width
		}
		if !cell.Continuation && !cell.Style.Has(vt.AttrHidden) {
			cellContent = cell.Content
		}
	}

	if forceReset {
		ctrl.blinkResetSeq++
	}
	next := cursorViewSnapshot{
		col:       col,
		viewRow:   viewRow,
		visible:   visible,
		imeMarked: ctrl.imeMarked.Load(),
		style:     cur.Style,
		blink:     cur.Blink,
		color:     cur.Color,
		span:      cellSpan,
		content:   cellContent,
		reset:     ctrl.blinkResetSeq,
	}
	changed := next != ctrl.lastCursor
	if changed {
		if next.col != ctrl.lastCursor.col || next.viewRow != ctrl.lastCursor.viewRow {
			ctrl.blinkResetSeq++
			next.reset = ctrl.blinkResetSeq
		}
		ctrl.lastCursor = next
	}
	ctrl.cursorMu.Unlock()

	if changed {
		ctrl.cursorRev.Update(func(n uint64) uint64 { return n + 1 })
	}
}

func (ctrl *termCtrl) syncFocusState(focused bool) {
	if ctrl.hasFocusState && ctrl.lastFocused == focused {
		return
	}
	ctrl.hasFocusState = true
	ctrl.lastFocused = focused
	if ctrl.sess != nil {
		if focused {
			_ = ctrl.sess.Focus()
		} else {
			_ = ctrl.sess.Blur()
		}
	} else if ctrl.eng != nil {
		if focused {
			ctrl.eng.Focus()
		} else {
			ctrl.eng.Blur()
		}
	}
	if ctrl.opts.DimUnfocused > 0 {
		ctrl.canvasRef.RequestDraw()
	}
}

func (ctrl *termCtrl) renderCursorLayer(c *ui.Ctx, focused bool) {
	if ctrl.eng == nil {
		return
	}
	ctrl.eng.SnapshotInto(&ctrl.snap)
	col, viewRow, visible := ctrl.snap.VisibleCursor()
	cur := ctrl.snap.Cursor
	var cellSpan uint8 = 1
	var cellContent string
	var cellStyle vt.Style
	if visible {
		cell := ctrl.snap.CellAt(col, viewRow)
		if cell.Width > 1 {
			cellSpan = cell.Width
		}
		if !cell.Continuation && !cell.Style.Has(vt.AttrHidden) {
			cellContent = cell.Content
			cellStyle = cell.Style
		}
	}
	_, _, cursorCol := resolvedDefaultColors(&ctrl.snap, &ctrl.theme)
	if !cur.Color.IsDefault() {
		cursorCol = vtColorToUI(cur.Color, cursorCol, &ctrl.theme.Palette, ctrl.snap.PaletteOverrides)
	}

	marked := ctrl.imeMarked.Load()
	ctrl.cursorMu.Lock()
	resetSeq := ctrl.blinkResetSeq
	ctrl.lastCursor = cursorViewSnapshot{
		col:       col,
		viewRow:   viewRow,
		visible:   visible,
		imeMarked: marked,
		style:     cur.Style,
		blink:     cur.Blink,
		color:     cur.Color,
		span:      cellSpan,
		content:   cellContent,
		reset:     resetSeq,
	}
	ctrl.cursorMu.Unlock()

	if !visible || marked {
		return
	}

	ox, oy := ctrl.gridOrigin()
	cx := ox + float32(col)*ctrl.charW
	cy := oy + float32(viewRow)*ctrl.cellH
	cw := ctrl.charW * float32(max(int(cellSpan), 1))
	ch := ctrl.cellH

	reduceMotion := c.Env().Preferences.ReduceMotion
	blinkActive := focused && cur.Blink && !ctrl.opts.DisableCursorBlink && !reduceMotion && !ctrl.dragActive
	blinkCh := ui.Tween(c, blinkActive, 1, 0, motion.TweenSpec{
		Duration:  2 * cursorBlinkInterval,
		Repeat:    -1,
		CurveKind: motion.CurveStep,
	}, resetSeq)

	switch cur.Style {
	case vt.CursorBar:
		barW := max(float32(2), ctrl.charW*0.18)
		box := ui.Box(c).
			Absolute().
			PassThrough().
			Pos(cx, cy).
			Size(ui.Px(barW), ui.Px(ch))
		if focused {
			box.Bg(cursorCol).Bind().Opacity(blinkCh)
		} else {
			box.Bg(cursorCol.WithAlpha(0.45))
		}
	case vt.CursorUnderline:
		ulH := max(float32(2), ctrl.cellH*0.12)
		box := ui.Box(c).
			Absolute().
			PassThrough().
			Pos(cx, cy+ch-ulH).
			Size(ui.Px(cw), ui.Px(ulH))
		if focused {
			box.Bg(cursorCol).Bind().Opacity(blinkCh)
		} else {
			box.Bg(cursorCol.WithAlpha(0.45))
		}
	default: // vt.CursorBlock
		box := ui.Box(c).
			Absolute().
			PassThrough().
			Pos(cx, cy).
			Size(ui.Px(cw), ui.Px(ch))
		if !focused {
			// Hollow outline cursor when terminal is unfocused.
			box.Border(ui.Border{Width: 1.5, Color: cursorCol})
			return
		}
		cursorTextCol := ctrl.theme.CursorText
		if cursorTextCol.IsZero() {
			cursorTextCol = ctrl.theme.Background
		}
		if cellContent != "" && cellContent != " " {
			st := ctrl.theme.Font
			if cellStyle.Has(vt.AttrBold) {
				st.Weight = max(st.Weight, 700)
			}
			if cellStyle.Has(vt.AttrItalic) {
				st.Italic = true
			}
			lay := ctrl.cache.shape(ctrl.ts, cellContent, st)
			textOff := ctrl.cache.textOff
			box.Bg(cursorCol).
				Draw(func(cv *ui.Canvas, rect geom.RectF) {
					if lay != nil {
						cv.DrawText(float32(rect.X), float32(rect.Y)+textOff, lay, cursorTextCol)
					}
				}).
				Bind().
				Opacity(blinkCh)
		} else {
			box.Bg(cursorCol).Bind().Opacity(blinkCh)
		}
	}
}

func (ctrl *termCtrl) renderHoverLinkHitbox(c *ui.Ctx) {
	if !ctrl.hoverLinkActive || !ctrl.hoverLinkMod {
		return
	}
	ctrl.refreshSnapshot()
	viewRow, ok := vt.BufferToViewportRow(ctrl.hoverLink.Row, ctrl.snap.ScrollOffset, ctrl.snap.Rows)
	if !ok {
		return
	}
	ox, oy := ctrl.gridOrigin()
	x := ox + float32(ctrl.hoverLink.StartCol)*ctrl.charW
	y := oy + float32(viewRow)*ctrl.cellH
	w := float32(max(ctrl.hoverLink.EndCol-ctrl.hoverLink.StartCol+1, 1)) * ctrl.charW
	ui.Box(c).
		Absolute().
		Pos(x, y).
		Size(ui.Px(w), ui.Px(ctrl.cellH)).
		Cursor(input.CursorPointer).
		Input(ui.Input{
			OnPointerDown: func(ev *ui.InputEvent) {
				if ev.Button == input.ButtonPrimary && ctrl.isPrimaryLinkMod(ev.Mods) {
					if ctrl.opts.OnHyperlink != nil {
						ctrl.opts.OnHyperlink(ctrl.hoverLink)
					}
					ev.StopPropagation()
					return
				}
				// Translate local coords back to root and forward.
				ev.LocalX += x
				ev.LocalY += y
				ctrl.handlePointerDown(ev)
			},
			OnPointerMove: func(ev *ui.InputEvent) {
				ev.LocalX += x
				ev.LocalY += y
				ctrl.handlePointerMove(ev)
			},
		})
}

func (ctrl *termCtrl) handleLayout(w, h float32) {
	if math.Abs(float64(w-ctrl.viewportW)) <= 0.5 && math.Abs(float64(h-ctrl.viewportH)) <= 0.5 {
		return
	}
	ctrl.viewportW = w
	ctrl.viewportH = h
	ctrl.syncViewportGridSize(false, false)
	ctrl.canvasRef.RequestDraw()
}

func (ctrl *termCtrl) syncViewportGridSize(force, duringBuild bool) {
	pad := ctrl.padding()
	availW := ctrl.viewportW - pad.Left - pad.Right
	if !ctrl.opts.HideScrollbar && ctrl.opts.RenderScrollbar == nil {
		availW -= scrollbarWidth
	}
	availH := ctrl.viewportH - pad.Top - pad.Bottom
	if ctrl.charW <= 0 || ctrl.cellH <= 0 || availW <= 0 || availH <= 0 {
		return
	}
	cols := max(int(availW/ctrl.charW), 2)
	rows := max(int(availH/ctrl.cellH), 1)
	ctrl.resizeGridInternal(cols, rows, force, duringBuild)
}

func (ctrl *termCtrl) resizeGrid(cols, rows int, force bool) {
	ctrl.resizeGridInternal(cols, rows, force, false)
}

func (ctrl *termCtrl) resizeGridInternal(cols, rows int, force, duringBuild bool) {
	if ctrl.eng == nil {
		return
	}
	if cols < 1 {
		cols = 1
	}
	if rows < 1 {
		rows = 1
	}
	curCols, curRows := ctrl.eng.Size()
	if !force && cols == curCols && rows == curRows && cols == ctrl.lastCols && rows == ctrl.lastRows {
		return
	}
	ctrl.lastCols = cols
	ctrl.lastRows = rows
	scale := max(ctrl.lastScale, 1)
	pxW := int(math.Round(float64(ctrl.charW * scale)))
	pxH := int(math.Round(float64(ctrl.cellH * scale)))
	if ctrl.sess != nil {
		_ = ctrl.sess.ResizePixels(cols, rows, pxW, pxH)
	} else {
		ctrl.eng.Resize(cols, rows)
		if pxW > 0 && pxH > 0 {
			ctrl.eng.SetCellPixelSize(pxW, pxH)
		}
	}
	if !duringBuild {
		ctrl.syncCursorState(false)
		ctrl.canvasRef.RequestDraw()
	}
	if ctrl.opts.OnResize != nil {
		ctrl.opts.OnResize(cols, rows)
	}
}

func (ctrl *termCtrl) cursorLocalRect() (geom.RectF, bool) {
	if ctrl.eng == nil {
		return geom.RectF{}, false
	}
	ctrl.refreshSnapshot()
	col, viewRow, visible := ctrl.snap.VisibleCursor()
	if !visible {
		return geom.RectF{}, false
	}
	ox, oy := ctrl.gridOrigin()
	return geom.RectF{
		X: float64(ox + float32(col)*ctrl.charW),
		Y: float64(oy + float32(viewRow)*ctrl.cellH),
		W: float64(ctrl.charW),
		H: float64(ctrl.cellH),
	}, true
}

func (ctrl *termCtrl) localPointToCell(localX, localY float32) (col, viewRow int) {
	ox, oy := ctrl.gridOrigin()
	if ctrl.charW <= 0 || ctrl.cellH <= 0 {
		return 0, 0
	}
	col = int(math.Floor(float64((localX - ox) / ctrl.charW)))
	viewRow = int(math.Floor(float64((localY - oy) / ctrl.cellH)))
	maxCol := max(ctrl.snap.Cols-1, 0)
	maxRow := max(ctrl.snap.Rows-1, 0)
	if col < 0 {
		col = 0
	} else if col > maxCol {
		col = maxCol
	}
	if viewRow < 0 {
		viewRow = 0
	} else if viewRow > maxRow {
		viewRow = maxRow
	}
	return col, viewRow
}

func (ctrl *termCtrl) localPointToBufferPos(localX, localY float32) vt.Pos {
	ctrl.refreshSnapshot()
	col, viewRow := ctrl.localPointToCell(localX, localY)
	return vt.Pos{
		Col: col,
		Row: vt.ViewportToBufferRow(viewRow, ctrl.snap.ScrollOffset),
	}
}

func (ctrl *termCtrl) requestGridRedraw() {
	ctrl.canvasRef.RequestDraw()
}

func (ctrl *termCtrl) bumpOverlay() {
	ctrl.overlayRev.Update(func(n uint64) uint64 { return n + 1 })
}

func (ctrl *termCtrl) sendKey(ev vt.KeyEvent) {
	if ctrl.opts.ReadOnly {
		return
	}
	if ctrl.sess != nil {
		_ = ctrl.sess.SendKey(ev)
	} else if ctrl.eng != nil {
		ctrl.eng.SendKey(ev)
	}
}

func (ctrl *termCtrl) sendText(txt string) {
	if ctrl.opts.ReadOnly || txt == "" {
		return
	}
	if ctrl.sess != nil {
		_ = ctrl.sess.SendText(txt)
	} else if ctrl.eng != nil {
		ctrl.eng.SendText(txt)
	}
}

func (ctrl *termCtrl) sendRaw(seq []byte) {
	if ctrl.opts.ReadOnly || len(seq) == 0 {
		return
	}
	if ctrl.sess != nil {
		_, _ = ctrl.sess.WriteInput(seq)
	} else if ctrl.eng != nil {
		ctrl.eng.SendText(string(seq))
	}
}

func (ctrl *termCtrl) sendMouse(ev vt.MouseEvent) {
	if ctrl.opts.ReadOnly {
		return
	}
	if ctrl.sess != nil {
		_ = ctrl.sess.SendMouse(ev)
	} else if ctrl.eng != nil {
		ctrl.eng.SendMouse(ev)
	}
}

func (ctrl *termCtrl) jumpToBottomIfConfigured() {
	if ctrl.opts.NoJumpToBottomOnKey || ctrl.eng == nil {
		return
	}
	if ctrl.eng.ScrollOffset() > 0 {
		ctrl.scrollToBottom()
	}
}

func (ctrl *termCtrl) setScrollOffset(lines int) {
	if ctrl.eng == nil {
		return
	}
	prev := ctrl.eng.ScrollOffset()
	ctrl.eng.SetScrollOffset(lines)
	if ctrl.eng.ScrollOffset() != prev {
		ctrl.scrollFrac = 0
		ctrl.syncCursorState(false)
		ctrl.requestGridRedraw()
		if ctrl.opts.RenderScrollbar != nil {
			ctrl.bumpOverlay()
		}
	}
}

func (ctrl *termCtrl) scrollByLines(delta int) {
	if ctrl.eng == nil || delta == 0 {
		return
	}
	prev := ctrl.eng.ScrollOffset()
	ctrl.eng.ScrollBy(delta)
	if ctrl.eng.ScrollOffset() != prev {
		ctrl.syncCursorState(false)
		ctrl.requestGridRedraw()
		if ctrl.opts.RenderScrollbar != nil {
			ctrl.bumpOverlay()
		}
	}
}

func (ctrl *termCtrl) scrollToBottom() {
	ctrl.setScrollOffset(0)
}

func (ctrl *termCtrl) scrollBufferRowIntoView(bufRow int) {
	if ctrl.eng == nil {
		return
	}
	ctrl.refreshSnapshot()
	if ctrl.snap.AltScreen {
		return
	}
	if _, visible := vt.BufferToViewportRow(bufRow, ctrl.snap.ScrollOffset, ctrl.snap.Rows); visible {
		return
	}
	// Center bufRow inside the viewport when possible.
	targetViewRow := ctrl.snap.Rows / 2
	desiredOffset := max(targetViewRow-bufRow, 0)
	ctrl.setScrollOffset(desiredOffset)
}

func (ctrl *termCtrl) jumpToPrompt(dir int) bool {
	if ctrl.eng == nil {
		return false
	}
	ctrl.refreshSnapshot()
	if ctrl.snap.AltScreen {
		return false
	}
	topBufRow := vt.ViewportToBufferRow(0, ctrl.snap.ScrollOffset)
	var (
		targetRow int
		ok        bool
	)
	if dir < 0 {
		targetRow, ok = ctrl.eng.PrevPromptRow(topBufRow)
	} else {
		targetRow, ok = ctrl.eng.NextPromptRow(topBufRow)
	}
	if !ok {
		return false
	}
	desiredOffset := max(-targetRow, 0)
	ctrl.setScrollOffset(desiredOffset)
	return true
}

func (ctrl *termCtrl) selectedText() string {
	if ctrl.eng == nil || ctrl.sel.IsEmpty() {
		return ""
	}
	return ctrl.eng.SelectedTextWithOptions(ctrl.sel, vt.ExtractOptions{
		VisibleOnly: ctrl.opts.CopyVisibleOnly,
	})
}

func (ctrl *termCtrl) emitSelectionChange() {
	if ctrl.opts.OnSelection != nil {
		ctrl.opts.OnSelection(ctrl.selectedText())
	}
}

func (ctrl *termCtrl) selectAll() {
	if ctrl.eng == nil {
		return
	}
	ctrl.sel = ctrl.eng.SelectAll()
	ctrl.emitSelectionChange()
	ctrl.requestGridRedraw()
}

func (ctrl *termCtrl) clearSelection() {
	if ctrl.sel.IsEmpty() {
		return
	}
	ctrl.sel.Clear()
	ctrl.emitSelectionChange()
	ctrl.requestGridRedraw()
}

func (ctrl *termCtrl) readClipboard() string {
	if ctrl.opts.ReadClipboard != nil {
		return ctrl.opts.ReadClipboard()
	}
	return safeReadClipboard()
}

func (ctrl *termCtrl) writeClipboard(s string) {
	if ctrl.opts.WriteClipboard != nil {
		ctrl.opts.WriteClipboard(s)
		return
	}
	safeWriteClipboard(s)
}

func (ctrl *termCtrl) copySelection() bool {
	txt := ctrl.selectedText()
	if txt == "" {
		return false
	}
	ctrl.writeClipboard(txt)
	return true
}

func (ctrl *termCtrl) pasteFromClipboard() {
	txt := ctrl.readClipboard()
	if txt != "" {
		ctrl.pasteText(txt)
	}
}

func (ctrl *termCtrl) pasteText(txt string) {
	if txt == "" || ctrl.opts.ReadOnly {
		return
	}
	if ctrl.opts.OnPaste != nil && ctrl.opts.OnPaste(txt) {
		return
	}
	ctrl.jumpToBottomIfConfigured()
	if ctrl.sess != nil {
		_ = ctrl.sess.Paste(txt)
	} else if ctrl.eng != nil {
		ctrl.eng.Paste(txt)
	}
	ctrl.resetCursorBlink()
}

func (ctrl *termCtrl) clearScreen() {
	if ctrl.eng == nil {
		return
	}
	ctrl.sel.Clear()
	ctrl.eng.ClearScreen()
	ctrl.syncCursorState(true)
	ctrl.requestGridRedraw()
}

func (ctrl *termCtrl) openSearch(initialQuery string) {
	ctrl.searchOpen = true
	if initialQuery != "" {
		ctrl.runSearch(initialQuery, ctrl.search.Options, true)
		return
	}
	ctrl.bumpOverlay()
	ctrl.requestGridRedraw()
}

func (ctrl *termCtrl) closeSearch() {
	if !ctrl.searchOpen && ctrl.search.Total() == 0 {
		return
	}
	ctrl.searchOpen = false
	ctrl.search = vt.SearchStatus{}
	ctrl.searchErr = nil
	ctrl.bumpOverlay()
	ctrl.requestGridRedraw()
	ctrl.rootRef.Focus()
}

func (ctrl *termCtrl) runSearch(query string, opts vt.SearchOptions, reveal bool) {
	ctrl.searchOpen = true
	if ctrl.eng == nil || query == "" {
		ctrl.search.SetMatches(query, opts, nil)
		ctrl.searchErr = nil
		ctrl.bumpOverlay()
		ctrl.requestGridRedraw()
		return
	}
	matches, err := ctrl.eng.SearchWithError(query, opts)
	ctrl.searchErr = err
	ctrl.searchGen = ctrl.eng.Generation()
	ctrl.search.SetMatches(query, opts, matches)
	if reveal {
		if m, ok := ctrl.search.ActiveMatch(); ok {
			ctrl.scrollBufferRowIntoView(m.Start.Row)
		}
	}
	ctrl.bumpOverlay()
	ctrl.requestGridRedraw()
}

func (ctrl *termCtrl) findNext() bool {
	m, ok := ctrl.search.Next()
	if !ok {
		return false
	}
	ctrl.scrollBufferRowIntoView(m.Start.Row)
	ctrl.bumpOverlay()
	ctrl.requestGridRedraw()
	return true
}

func (ctrl *termCtrl) findPrev() bool {
	m, ok := ctrl.search.Prev()
	if !ok {
		return false
	}
	ctrl.scrollBufferRowIntoView(m.Start.Row)
	ctrl.bumpOverlay()
	ctrl.requestGridRedraw()
	return true
}

func (ctrl *termCtrl) dismissContextMenu() {
	if !ctrl.ctxMenuOpen {
		return
	}
	ctrl.ctxMenuOpen = false
	ctrl.bumpOverlay()
}

func isMacOS() bool {
	return runtime.GOOS == "darwin"
}

func (ctrl *termCtrl) isPrimaryLinkMod(mods input.Modifiers) bool {
	if isMacOS() {
		return mods&input.ModSuper != 0
	}
	return mods&input.ModCtrl != 0
}
