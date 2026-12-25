package view_test

import (
	"fmt"
	"runtime"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"ekesti.dev/etch-terminal/pty"
	"ekesti.dev/etch-terminal/view"
	"ekesti.dev/etch-terminal/vt"
	"ekesti.dev/etch/sys/input"
	"ekesti.dev/etch/ui"
	"ekesti.dev/etch/ui/uitest"
	limntheme "ekesti.dev/limn/theme"
)

func primaryLinkMod() input.Modifiers {
	if runtime.GOOS == "darwin" {
		return input.ModSuper
	}
	return input.ModCtrl
}

func TestTerminalRenderStylesWideCharsBoxDrawAndNoDevWarnings(t *testing.T) {
	t.Parallel()

	term := vt.New(vt.Options{Cols: 80, Rows: 24})
	defer term.Close()

	// Exercise 16 ANSI, 256-color, truecolor RGB, bold/dim/italic, all underline
	// styles + colored underline, strikethrough, inverse, hidden, wide CJK/emoji,
	// box drawing, block elements, and dynamic OSC 10/11/4 colors.
	sample := strings.Join([]string{
		"\x1b[1;31mBoldRed\x1b[0m \x1b[2;32mDimGreen\x1b[0m \x1b[3;34mItalicBlue\x1b[0m \x1b[7mInverse\x1b[0m \x1b[8mSecret\x1b[0m \x1b[9mStrike\x1b[0m",
		"\x1b[4mSingle\x1b[0m \x1b[4:2mDouble\x1b[0m \x1b[4:3;58:2::255:80:80mCurlyRed\x1b[0m \x1b[4:4mDotted\x1b[0m \x1b[4:5mDashed\x1b[0m",
		"\x1b[38;5;208;48;5;236m256Color\x1b[0m \x1b[38;2;120;220;255;48;2;30;40;60mTrueColorRGB\x1b[0m",
		"Wide CJK: 日本語テスト  Emoji: 🚀🔥✨  End",
		"Box: ┌──┬──┐ ╭──╮ ╔══╗ ╱╲╳ ┄┆",
		"     │  │  │ │  │ ║  ║ ▀▄█░▒▓▙▜",
		"     └──┴──┘ ╰──╯ ╚══╝ ▁▂▃▄▅▆▇█",
	}, "\r\n")
	_, _ = term.Write([]byte(sample))

	th := view.TokyoNightTheme()
	th.MinimumContrast = 4.5
	th.BoldIsBright = true

	var ctrl view.TerminalController
	tv, err := uitest.NewTestRoot(func(c *ui.Ctx) {
		ui.Box(c).Fill().Body(func() {
			view.Terminal(c, term, view.TerminalOpts{
				TestID:       "styled-term",
				Controller:   &ctrl,
				Theme:        th,
				DimUnfocused: 0.78,
			}).Fill()
		})
	}, uitest.TestRootOpts{
		Width:   720,
		Height:  420,
		Backend: uitest.BackendSoftware,
	})
	if err != nil {
		t.Fatalf("NewTestRoot: %v", err)
	}
	defer tv.Close()

	tv.StepFrame(16 * time.Millisecond)
	tv.FocusTestID(t, "styled-term")
	tv.StepFrame(16 * time.Millisecond)

	// Verify dynamic OSC 11 background + OSC 4 palette override render cleanly.
	_, _ = term.Write([]byte("\x1b]4;1;rgb:ff/22/44\x07\x1b]11;rgb:10/14/1c\x07"))
	ctrl.Refresh()
	tv.StepFrame(16 * time.Millisecond)

	shot := tv.Screenshot()
	if shot == nil || shot.Bounds().Dx() != 720 || shot.Bounds().Dy() != 420 {
		t.Fatalf("unexpected screenshot bounds: %v", shot)
	}
	tv.AssertNoDevWarnings(t)
}

func TestTerminalL1CursorBlinkAndVisualBellZeroParentRebuilds(t *testing.T) {
	t.Parallel()

	term := vt.New(vt.Options{Cols: 60, Rows: 16})
	defer term.Close()
	_, _ = term.Write([]byte("prompt$ ls -la"))

	var ctrl view.TerminalController
	parentBuilds := 0
	var bellCount atomic.Int32

	tv, err := uitest.NewTestRoot(func(c *ui.Ctx) {
		parentBuilds++
		ui.Box(c).Fill().Body(func() {
			view.Terminal(c, term, view.TerminalOpts{
				TestID:     "blink-term",
				Controller: &ctrl,
				OnBell: func() {
					bellCount.Add(1)
				},
			}).Fill()
		})
	}, uitest.TestRootOpts{
		Width:   640,
		Height:  360,
		Backend: uitest.BackendNoop,
	})
	if err != nil {
		t.Fatalf("NewTestRoot: %v", err)
	}
	defer tv.Close()

	tv.StepFrame(16 * time.Millisecond)
	tv.FocusTestID(t, "blink-term")
	tv.Settle(10)
	buildsAfterFocus := parentBuilds

	// Advance 2.5s across multiple 530ms blink flips: must cause 0 parent L2 rebuilds!
	for range 50 {
		tv.StepFrame(50 * time.Millisecond)
	}
	if parentBuilds != buildsAfterFocus {
		t.Fatalf("cursor blink caused %d unexpected parent L2 rebuilds (before=%d, after=%d)",
			parentBuilds-buildsAfterFocus, buildsAfterFocus, parentBuilds)
	}

	// Trigger BEL (\a): visual bell L1 tween must also cause 0 parent rebuilds!
	_, _ = term.Write([]byte("\a"))
	ctrl.Refresh()
	for range 15 {
		tv.StepFrame(20 * time.Millisecond)
	}
	if bellCount.Load() != 1 {
		t.Fatalf("bellCount = %d, want 1", bellCount.Load())
	}
	if parentBuilds != buildsAfterFocus {
		t.Fatalf("visual bell caused %d unexpected parent L2 rebuilds", parentBuilds-buildsAfterFocus)
	}

	// Exercise bar & underline cursor styles and unfocused hollow block cursor.
	_, _ = term.Write([]byte("\x1b[5 q")) // blinking bar
	ctrl.Refresh()
	tv.StepFrame(16 * time.Millisecond)
	_, _ = term.Write([]byte("\x1b[3 q")) // blinking underline
	ctrl.Refresh()
	tv.StepFrame(16 * time.Millisecond)
	_, _ = term.Write([]byte("\x1b[1 q")) // blinking block
	ctrl.Refresh()
	ctrl.Blur()
	tv.StepFrame(16 * time.Millisecond)

	tv.AssertNoDevWarnings(t)
}

func TestTerminalResizeSyncToPTYAndVT(t *testing.T) {
	t.Parallel()

	mp := pty.NewMockPTY()
	sess, err := pty.NewSession(mp, pty.SessionOptions{
		ResizeDebounce: -1, // immediate PTY resize for deterministic test
		NotifyInterval: -1,
	})
	if err != nil {
		t.Fatalf("NewSession: %v", err)
	}
	defer sess.Close()

	var ctrl view.TerminalController
	var lastCols, lastRows int
	tv, err := uitest.NewTestRoot(func(c *ui.Ctx) {
		ui.Box(c).Fill().Body(func() {
			view.SessionTerminal(c, sess, view.TerminalOpts{
				TestID:     "resize-term",
				Controller: &ctrl,
				OnResize: func(cols, rows int) {
					lastCols, lastRows = cols, rows
				},
			}).Fill()
		})
	}, uitest.TestRootOpts{
		Width:   640,
		Height:  360,
		Backend: uitest.BackendNoop,
	})
	if err != nil {
		t.Fatalf("NewTestRoot: %v", err)
	}
	defer tv.Close()

	tv.StepFrame(16 * time.Millisecond)

	initCols, initRows := ctrl.Cols(), ctrl.Rows()
	if initCols < 40 || initRows < 10 {
		t.Fatalf("initial grid size too small: %dx%d", initCols, initRows)
	}
	if lastCols != initCols || lastRows != initRows {
		t.Fatalf("OnResize = (%d,%d), want (%d,%d)", lastCols, lastRows, initCols, initRows)
	}

	// Grow viewport and verify cols/rows expand in both VT and MockPTY.
	tv.Resize(1040, 620, 1)
	tv.StepFrame(16 * time.Millisecond)

	newCols, newRows := ctrl.Cols(), ctrl.Rows()
	if newCols <= initCols || newRows <= initRows {
		t.Fatalf("expected grid growth after Resize(1040,620): before=%dx%d after=%dx%d",
			initCols, initRows, newCols, newRows)
	}
	resizes := mp.Resizes()
	if len(resizes) == 0 {
		t.Fatal("expected MockPTY to receive resize calls")
	}
	latest := resizes[len(resizes)-1]
	if latest.Cols != newCols || latest.Rows != newRows {
		t.Fatalf("MockPTY latest resize = %dx%d, want %dx%d", latest.Cols, latest.Rows, newCols, newRows)
	}
	tv.AssertNoDevWarnings(t)
}

func TestTerminalTypingKeyEncodingOptionAsAltAndKeybinds(t *testing.T) {
	t.Parallel()

	mp := pty.NewMockPTY()
	sess, err := pty.NewSession(mp, pty.SessionOptions{
		ResizeDebounce: -1,
		NotifyInterval: -1,
	})
	if err != nil {
		t.Fatalf("NewSession: %v", err)
	}
	defer sess.Close()

	customFired := false
	tv, err := uitest.NewTestRoot(func(c *ui.Ctx) {
		ui.Box(c).Fill().Body(func() {
			view.SessionTerminal(c, sess, view.TerminalOpts{
				TestID:      "key-term",
				OptionAsAlt: view.OptionAsAltBoth,
				Keybinds: []view.Keybind{
					{
						Key:  input.KeyF2,
						Mods: input.ModShift,
						Handler: func() bool {
							customFired = true
							return true
						},
					},
					{
						// Performable copy with empty selection must fall through to Ctrl+D.
						Key:         input.KeyD,
						Mods:        input.ModCtrl,
						Action:      view.ActionCopy,
						Performable: true,
					},
				},
			}).Fill()
		})
	}, uitest.TestRootOpts{
		Width:   640,
		Height:  360,
		Backend: uitest.BackendNoop,
	})
	if err != nil {
		t.Fatalf("NewTestRoot: %v", err)
	}
	defer tv.Close()

	tv.StepFrame(16 * time.Millisecond)
	tv.FocusTestID(t, "key-term")
	tv.StepFrame(16 * time.Millisecond)

	// Ctrl+Shift+C with empty selection must NOT leak SIGINT (\x03) into the PTY.
	tv.PressKey(input.KeyC, input.ModCtrl, input.ModShift)
	if leaked := string(mp.DrainInput()); leaked != "" {
		t.Fatalf("Ctrl+Shift+C with empty selection leaked %q to PTY", leaked)
	}

	tv.TypeText("echo hi")
	tv.PressKey(input.KeyEnter)
	tv.PressKey(input.KeyUp)
	tv.PressKey(input.KeyHome)
	tv.PressKey(input.KeyEnd)
	tv.PressKey(input.KeyC, input.ModCtrl)
	tv.PressKey(input.KeyB, input.ModAlt)
	tv.PressKey(input.KeyD, input.ModCtrl) // Performable copy fails -> sends 0x04
	tv.PressKey(input.KeyF2, input.ModShift)

	got := string(mp.DrainInput())
	for _, want := range []string{"echo hi", "\r", "\x1b[A", "\x1bOH", "\x1bOF", "\x03", "\x1bb", "\x04"} {
		if !strings.Contains(got, want) {
			t.Fatalf("PTY input %q missing expected sequence %q", got, want)
		}
	}
	if !customFired {
		t.Fatal("expected custom Shift+F2 keybind handler to fire")
	}
	tv.AssertNoDevWarnings(t)
}

func TestTerminalIMECompositionAndUTF16(t *testing.T) {
	t.Parallel()

	mp := pty.NewMockPTY()
	sess, err := pty.NewSession(mp, pty.SessionOptions{
		ResizeDebounce: -1,
		NotifyInterval: -1,
	})
	if err != nil {
		t.Fatalf("NewSession: %v", err)
	}
	defer sess.Close()

	tv, err := uitest.NewTestRoot(func(c *ui.Ctx) {
		ui.Box(c).Fill().Body(func() {
			view.SessionTerminal(c, sess, view.TerminalOpts{
				TestID: "ime-term",
			}).Fill()
		})
	}, uitest.TestRootOpts{
		Width:   640,
		Height:  360,
		Backend: uitest.BackendSoftware,
	})
	if err != nil {
		t.Fatalf("NewTestRoot: %v", err)
	}
	defer tv.Close()

	tv.StepFrame(16 * time.Millisecond)
	tv.FocusTestID(t, "ime-term")
	tv.StepFrame(16 * time.Millisecond)

	ti := tv.Harness().TextInputState()
	if !ti.Active || ti.Client == nil {
		t.Fatalf("expected active TextInputClient when focused, got %+v", ti)
	}

	// Start preedit composition (with emoji surrogate pair + CJK).
	ti.Client.SetMarkedText(nil, "😀日本", input.TextRange{Start: 4, End: 4})
	tv.StepFrame(16 * time.Millisecond)

	mr, ok := ti.Client.MarkedRange()
	// 😀 = 2 UTF-16 code units, 日 = 1, 本 = 1 => total 4.
	if !ok || mr.Start != 0 || mr.End != 4 {
		t.Fatalf("MarkedRange = (%+v, %v), want ({0,4}, true)", mr, ok)
	}
	rect, _, okBounds := ti.Client.BoundsForRange(mr)
	if !okBounds || rect.W <= 0 || rect.H <= 0 {
		t.Fatalf("BoundsForRange failed: rect=%+v ok=%v", rect, okBounds)
	}

	// Commit text to PTY.
	ti.Client.ReplaceText(nil, "日本語")
	tv.StepFrame(16 * time.Millisecond)

	if _, stillMarked := ti.Client.MarkedRange(); stillMarked {
		t.Fatal("expected marked range cleared after IME commit")
	}
	if got := string(mp.DrainInput()); got != "日本語" {
		t.Fatalf("PTY input after IME commit = %q, want %q", got, "日本語")
	}
	tv.AssertNoDevWarnings(t)
}

func TestTerminalSelectionCharWordLineBlockCopyPasteAndOSC52(t *testing.T) {
	t.Parallel()

	mp := pty.NewMockPTY()
	sess, err := pty.NewSession(mp, pty.SessionOptions{
		ResizeDebounce: -1,
		NotifyInterval: -1,
	})
	if err != nil {
		t.Fatalf("NewSession: %v", err)
	}
	defer sess.Close()

	mp.FeedOutputString("alpha beta gamma\r\n11111 22222 33333\r\nvisible \x1b[8mhidden\x1b[0m tail\r\n\x1b[?2004h")
	// Wait briefly for mock session readLoop to parse bytes.
	deadline := time.Now().Add(time.Second)
	for time.Now().Before(deadline) {
		if sess.Engine().Modes().BracketedPaste {
			break
		}
		time.Sleep(2 * time.Millisecond)
	}

	var ctrl view.TerminalController
	var clipBuf string
	var osc52Data string
	var lastSelection string

	tv, err := uitest.NewTestRoot(func(c *ui.Ctx) {
		ui.Box(c).Fill().Body(func() {
			view.SessionTerminal(c, sess, view.TerminalOpts{
				TestID:           "sel-term",
				Controller:       &ctrl,
				CopyVisibleOnly:  true,
				MiddleClickPaste: true,
				ReadClipboard:    func() string { return clipBuf },
				WriteClipboard:   func(s string) { clipBuf = s },
				OnClipboard: func(_ byte, data []byte) {
					osc52Data = string(data)
				},
				OnSelection: func(s string) {
					lastSelection = s
				},
			}).Fill()
		})
	}, uitest.TestRootOpts{
		Width:   640,
		Height:  360,
		Backend: uitest.BackendSoftware,
	})
	if err != nil {
		t.Fatalf("NewTestRoot: %v", err)
	}
	defer tv.Close()

	tv.StepFrame(16 * time.Millisecond)
	cw, ch := ctrl.CellSize()
	pad := float64(8)

	// 1. Char drag selection across "alpha" (row 0, cols 0..4).
	tv.Drag(pad+float64(cw)*0.5, pad+float64(ch)*0.5, pad+float64(cw)*4.5, pad+float64(ch)*0.5)
	if got := ctrl.SelectedText(); got != "alpha" {
		t.Fatalf("char drag SelectedText = %q, want %q", got, "alpha")
	}
	if lastSelection != "alpha" {
		t.Fatalf("OnSelection = %q, want %q", lastSelection, "alpha")
	}

	// Copy via Ctrl+Shift+C (works cross-platform) and verify clipboard.
	tv.PressKey(input.KeyC, input.ModCtrl, input.ModShift)
	if clipBuf != "alpha" {
		t.Fatalf("clipboard after copy = %q, want %q", clipBuf, "alpha")
	}

	// Paste via Ctrl+Shift+V with bracketed paste enabled.
	clipBuf = "pasted-text"
	tv.PressKey(input.KeyV, input.ModCtrl, input.ModShift)
	if got := string(mp.DrainInput()); got != "\x1b[200~pasted-text\x1b[201~" {
		t.Fatalf("bracketed paste PTY input = %q, want bracketed sequence", got)
	}

	// 2. Double-click word selection on "beta" (row 0, col 7).
	tv.DoubleClickAt(pad+float64(cw)*7.5, pad+float64(ch)*0.5)
	if got := ctrl.SelectedText(); got != "beta" {
		t.Fatalf("double-click SelectedText = %q, want %q", got, "beta")
	}

	// 3. Triple-click line selection on row 2 ("visible hidden tail") with CopyVisibleOnly=true.
	y2 := pad + float64(ch)*2.5
	x2 := pad + float64(cw)*2.5
	tv.SendEvent(uitest.Event{Kind: uitest.PointerDown, X: x2, Y: y2, Button: input.ButtonPrimary, Buttons: 1, Clicks: 3})
	tv.SendEvent(uitest.Event{Kind: uitest.PointerUp, X: x2, Y: y2, Button: input.ButtonPrimary, Clicks: 3})
	tv.StepFrame(16 * time.Millisecond)
	gotLine := ctrl.SelectedText()
	if strings.Contains(gotLine, "hidden") || !strings.Contains(gotLine, "visible") || !strings.Contains(gotLine, "tail") {
		t.Fatalf("triple-click CopyVisibleOnly SelectedText = %q", gotLine)
	}

	// 4. Alt+Drag rectangular block selection over cols 0..4, rows 0..1 ("alpha\n11111").
	tv.SendEvent(uitest.Event{Kind: uitest.PointerDown, X: pad + float64(cw)*0.5, Y: pad + float64(ch)*0.5, Button: input.ButtonPrimary, Buttons: 1, Clicks: 1, Mods: input.ModAlt})
	tv.SendEvent(uitest.Event{Kind: uitest.PointerMove, X: pad + float64(cw)*4.5, Y: pad + float64(ch)*1.5, Buttons: 1, Mods: input.ModAlt})
	tv.SendEvent(uitest.Event{Kind: uitest.PointerUp, X: pad + float64(cw)*4.5, Y: pad + float64(ch)*1.5, Button: input.ButtonPrimary, Clicks: 1, Mods: input.ModAlt})
	tv.StepFrame(16 * time.Millisecond)
	if got := ctrl.SelectedText(); got != "alpha\n11111" {
		t.Fatalf("Alt+drag block SelectedText = %q, want %q", got, "alpha\n11111")
	}

	// 5. OSC 52 clipboard write callback.
	_, _ = sess.Engine().Write([]byte("\x1b]52;c;aGVsbG8=\x07"))
	if osc52Data != "hello" {
		t.Fatalf("OSC 52 OnClipboard = %q, want %q", osc52Data, "hello")
	}

	tv.AssertNoDevWarnings(t)
}

func TestTerminalScrollbackStickyBottomPromptJumpAndAltScreenWheel(t *testing.T) {
	t.Parallel()

	mp := pty.NewMockPTY()
	sess, err := pty.NewSession(mp, pty.SessionOptions{
		ResizeDebounce: -1,
		NotifyInterval: -1,
	})
	if err != nil {
		t.Fatalf("NewSession: %v", err)
	}
	defer sess.Close()

	var ctrl view.TerminalController
	parentBuilds := 0
	tv, err := uitest.NewTestRoot(func(c *ui.Ctx) {
		parentBuilds++
		ui.Box(c).Fill().Body(func() {
			view.SessionTerminal(c, sess, view.TerminalOpts{
				TestID:     "scroll-term",
				Controller: &ctrl,
			}).Fill()
		})
	}, uitest.TestRootOpts{
		Width:   640,
		Height:  320,
		Backend: uitest.BackendNoop,
	})
	if err != nil {
		t.Fatalf("NewTestRoot: %v", err)
	}
	defer tv.Close()

	tv.StepFrame(16 * time.Millisecond)
	tv.FocusTestID(t, "scroll-term")
	tv.Settle(5)
	buildsBaseline := parentBuilds

	// Write 80 lines with OSC 133 prompt marks every 20 lines.
	var sb strings.Builder
	for i := range 80 {
		if i%20 == 0 {
			sb.WriteString("\x1b]133;A\x07$ \x1b]133;B\x07")
		}
		fmt.Fprintf(&sb, "output line %03d\r\n", i)
	}
	_, _ = sess.Engine().Write([]byte(sb.String()))
	ctrl.Refresh()
	tv.StepFrame(16 * time.Millisecond)

	if ctrl.ScrollbackLen() == 0 {
		t.Fatal("expected non-zero scrollback after 80 lines")
	}
	if !ctrl.IsAtBottom() {
		t.Fatalf("expected IsAtBottom=true initially, offset=%d", ctrl.ScrollOffset())
	}

	// Scroll up into history via wheel: negative DY scrolls up in Etch!
	tv.Scroll(200, 150, 0, -90)
	if ctrl.ScrollOffset() <= 0 || ctrl.IsAtBottom() {
		t.Fatalf("expected ScrollOffset > 0 after wheel up, got %d", ctrl.ScrollOffset())
	}
	if parentBuilds != buildsBaseline {
		t.Fatalf("wheel scroll caused %d unexpected parent L2 rebuilds", parentBuilds-buildsBaseline)
	}

	// Typing a keystroke jumps back to bottom automatically.
	tv.TypeText("a")
	if !ctrl.IsAtBottom() {
		t.Fatalf("expected jump-to-bottom on keystroke, offset=%d", ctrl.ScrollOffset())
	}

	// OSC 133 prompt jump prev/next.
	if !ctrl.JumpToPrevPrompt() {
		t.Fatal("expected JumpToPrevPrompt to succeed")
	}
	if ctrl.ScrollOffset() <= 0 {
		t.Fatalf("expected ScrollOffset > 0 after JumpToPrevPrompt, got %d", ctrl.ScrollOffset())
	}
	ctrl.ScrollToBottom()

	// Enter alt screen without mouse tracking: wheel should send Up/Down arrows!
	_ = mp.DrainInput()
	_, _ = sess.Engine().Write([]byte("\x1b[?1049h\x1b[?1007h"))
	ctrl.Refresh()
	tv.StepFrame(16 * time.Millisecond)

	tv.Scroll(200, 150, 0, -40)
	gotUp := string(mp.DrainInput())
	if !strings.Contains(gotUp, "\x1b[A") {
		t.Fatalf("alt-screen wheel up sent %q, expected Up arrow", gotUp)
	}
	tv.Scroll(200, 150, 0, 40)
	gotDown := string(mp.DrainInput())
	if !strings.Contains(gotDown, "\x1b[B") {
		t.Fatalf("alt-screen wheel down sent %q, expected Down arrow", gotDown)
	}
	tv.AssertNoDevWarnings(t)
}

func TestTerminalMouseReportingAndShiftBypass(t *testing.T) {
	t.Parallel()

	mp := pty.NewMockPTY()
	sess, err := pty.NewSession(mp, pty.SessionOptions{
		ResizeDebounce: -1,
		NotifyInterval: -1,
	})
	if err != nil {
		t.Fatalf("NewSession: %v", err)
	}
	defer sess.Close()

	_, _ = sess.Engine().Write([]byte("clickable word\r\n\x1b[?1000h\x1b[?1006h"))

	var ctrl view.TerminalController
	tv, err := uitest.NewTestRoot(func(c *ui.Ctx) {
		ui.Box(c).Fill().Body(func() {
			view.SessionTerminal(c, sess, view.TerminalOpts{
				TestID:     "mouse-term",
				Controller: &ctrl,
			}).Fill()
		})
	}, uitest.TestRootOpts{
		Width:   640,
		Height:  320,
		Backend: uitest.BackendNoop,
	})
	if err != nil {
		t.Fatalf("NewTestRoot: %v", err)
	}
	defer tv.Close()

	tv.StepFrame(16 * time.Millisecond)
	cw, ch := ctrl.CellSize()
	pad := float64(8)

	// Normal click forwards SGR mouse press + release.
	tv.ClickAt(pad+float64(cw)*2.5, pad+float64(ch)*0.5)
	got := string(mp.DrainInput())
	if !strings.Contains(got, "\x1b[<0;") || !strings.Contains(got, "M") || !strings.Contains(got, "m") {
		t.Fatalf("expected SGR mouse sequence, got %q", got)
	}

	// Shift+drag bypasses mouse tracking and selects local text instead.
	tv.SendEvent(uitest.Event{Kind: uitest.PointerDown, X: pad + float64(cw)*0.5, Y: pad + float64(ch)*0.5, Button: input.ButtonPrimary, Buttons: 1, Clicks: 1, Mods: input.ModShift})
	tv.SendEvent(uitest.Event{Kind: uitest.PointerMove, X: pad + float64(cw)*8.5, Y: pad + float64(ch)*0.5, Buttons: 1, Mods: input.ModShift})
	tv.SendEvent(uitest.Event{Kind: uitest.PointerUp, X: pad + float64(cw)*8.5, Y: pad + float64(ch)*0.5, Button: input.ButtonPrimary, Clicks: 1, Mods: input.ModShift})
	tv.StepFrame(16 * time.Millisecond)
	if len(mp.DrainInput()) != 0 {
		t.Fatal("Shift-bypass drag must not forward mouse sequences to PTY")
	}
	if sel := ctrl.SelectedText(); sel != "clickable" {
		t.Fatalf("Shift-bypass SelectedText = %q, want %q", sel, "clickable")
	}
	tv.AssertNoDevWarnings(t)
}

func TestTerminalHyperlinksHoverAndClick(t *testing.T) {
	t.Parallel()

	term := vt.New(vt.Options{Cols: 80, Rows: 20})
	defer term.Close()
	_, _ = term.Write([]byte("\x1b]8;;https://ekesti.dev\x07EtchDocs\x1b]8;;\x07  visit https://example.com/guide\r\n"))

	var ctrl view.TerminalController
	var clicked []vt.LinkSpan
	tv, err := uitest.NewTestRoot(func(c *ui.Ctx) {
		ui.Box(c).Fill().Body(func() {
			view.Terminal(c, term, view.TerminalOpts{
				TestID:     "link-term",
				Controller: &ctrl,
				OnHyperlink: func(span vt.LinkSpan) {
					clicked = append(clicked, span)
				},
			}).Fill()
		})
	}, uitest.TestRootOpts{
		Width:   720,
		Height:  360,
		Backend: uitest.BackendSoftware,
	})
	if err != nil {
		t.Fatalf("NewTestRoot: %v", err)
	}
	defer tv.Close()

	tv.StepFrame(16 * time.Millisecond)
	cw, ch := ctrl.CellSize()
	pad := float64(8)
	mod := primaryLinkMod()

	// Hover + Cmd/Ctrl+Click on OSC 8 link at col 2.
	xOsc := pad + float64(cw)*2.5
	y0 := pad + float64(ch)*0.5
	tv.SendEvent(uitest.Event{Kind: uitest.PointerMove, X: xOsc, Y: y0, Mods: mod})
	tv.StepFrame(16 * time.Millisecond)
	tv.SendEvent(uitest.Event{Kind: uitest.PointerDown, X: xOsc, Y: y0, Button: input.ButtonPrimary, Buttons: 1, Clicks: 1, Mods: mod})
	tv.SendEvent(uitest.Event{Kind: uitest.PointerUp, X: xOsc, Y: y0, Button: input.ButtonPrimary, Clicks: 1, Mods: mod})
	tv.StepFrame(16 * time.Millisecond)

	// Cmd/Ctrl+Click on detected plain URL at col 20.
	xURL := pad + float64(cw)*20.5
	tv.SendEvent(uitest.Event{Kind: uitest.PointerMove, X: xURL, Y: y0, Mods: mod})
	tv.SendEvent(uitest.Event{Kind: uitest.PointerDown, X: xURL, Y: y0, Button: input.ButtonPrimary, Buttons: 1, Clicks: 1, Mods: mod})
	tv.SendEvent(uitest.Event{Kind: uitest.PointerUp, X: xURL, Y: y0, Button: input.ButtonPrimary, Clicks: 1, Mods: mod})
	tv.StepFrame(16 * time.Millisecond)

	if len(clicked) != 2 {
		t.Fatalf("clicked links = %+v, want 2", clicked)
	}
	if clicked[0].URL != "https://ekesti.dev" || !clicked[0].Explicit {
		t.Fatalf("first link = %+v, want OSC 8 https://ekesti.dev", clicked[0])
	}
	if clicked[1].URL != "https://example.com/guide" || clicked[1].Kind != vt.LinkURL {
		t.Fatalf("second link = %+v, want LinkURL https://example.com/guide", clicked[1])
	}
	tv.AssertNoDevWarnings(t)
}

func TestTerminalSearchHighlightNavigationAndOverlays(t *testing.T) {
	t.Parallel()

	term := vt.New(vt.Options{Cols: 60, Rows: 16})
	defer term.Close()

	var sb strings.Builder
	for i := range 50 {
		if i == 5 || i == 25 || i == 45 {
			fmt.Fprintf(&sb, "line %02d: ERR-%03d happened\r\n", i, i)
		} else {
			fmt.Fprintf(&sb, "line %02d: ok\r\n", i)
		}
	}
	_, _ = term.Write([]byte(sb.String()))

	var ctrl view.TerminalController
	tv, err := uitest.NewTestRoot(func(c *ui.Ctx) {
		ui.Box(c).Fill().Body(func() {
			view.Terminal(c, term, view.TerminalOpts{
				TestID:          "search-term",
				Controller:      &ctrl,
				DefaultOverlays: true,
			}).Fill()
		})
	}, uitest.TestRootOpts{
		Width:   640,
		Height:  320,
		Backend: uitest.BackendSoftware,
	})
	if err != nil {
		t.Fatalf("NewTestRoot: %v", err)
	}
	defer tv.Close()

	tv.StepFrame(16 * time.Millisecond)

	// Regex search across scrollback + screen.
	st, err := ctrl.Search(`ERR-\d+`, vt.SearchOptions{Regex: true, CaseSensitive: true})
	if err != nil {
		t.Fatalf("Search regex error: %v", err)
	}
	if st.Total() != 3 {
		t.Fatalf("search matches = %d, want 3", st.Total())
	}
	tv.StepFrame(16 * time.Millisecond)

	// Navigate to earliest match in scrollback and verify viewport scrolled to reveal it.
	ctrl.FindNext() // wraps from index 2 -> 0 (line 05 in scrollback)
	tv.StepFrame(16 * time.Millisecond)
	if ctrl.ScrollOffset() <= 0 {
		t.Fatalf("expected search FindNext to scroll scrollback match into view, offset=%d", ctrl.ScrollOffset())
	}

	// Invalid regex sets error gracefully without panicking.
	_, err = ctrl.Search(`[unclosed`, vt.SearchOptions{Regex: true})
	if err == nil {
		t.Fatal("expected error for invalid regex")
	}
	tv.StepFrame(16 * time.Millisecond)

	ctrl.CloseSearch()
	tv.StepFrame(16 * time.Millisecond)
	tv.AssertNoDevWarnings(t)
}

func TestTerminalAccessibilityCallbacksAndExitBanner(t *testing.T) {
	t.Parallel()

	mp := pty.NewMockPTY()
	var ctrl view.TerminalController
	sess, err := pty.NewSession(mp, pty.SessionOptions{
		ResizeDebounce: -1,
		NotifyInterval: -1,
		OnOutput:       ctrl.Refresh,
	})
	if err != nil {
		t.Fatalf("NewSession: %v", err)
	}
	defer sess.Close()

	var (
		gotTitle string
		gotCWD   string
		gotExit  atomic.Bool
		exitCode atomic.Int32
	)
	tv, err := uitest.NewTestRoot(func(c *ui.Ctx) {
		ui.Box(c).Fill().Body(func() {
			view.SessionTerminal(c, sess, view.TerminalOpts{
				TestID:          "a11y-term",
				Controller:      &ctrl,
				DefaultOverlays: true,
				OnTitle:         func(title string) { gotTitle = title },
				OnCWD:           func(cwd string) { gotCWD = cwd },
				OnExit: func(st pty.ExitStatus) {
					exitCode.Store(int32(st.Code))
					gotExit.Store(true)
				},
			}).Fill()
		})
	}, uitest.TestRootOpts{
		Width:   640,
		Height:  320,
		Backend: uitest.BackendSoftware,
	})
	if err != nil {
		t.Fatalf("NewTestRoot: %v", err)
	}
	defer tv.Close()

	tv.SetAccessibility(true)
	tv.StepFrame(16 * time.Millisecond)

	_, _ = sess.Engine().Write([]byte("\x1b]0;Build Shell\x07\x1b]7;file://host/Users/dev/app\x07hello a11y\r\nsecond row"))
	ctrl.Refresh()
	tv.StepFrame(16 * time.Millisecond)

	if gotTitle != "Build Shell" {
		t.Fatalf("OnTitle = %q, want %q", gotTitle, "Build Shell")
	}
	if gotCWD != "/Users/dev/app" {
		t.Fatalf("OnCWD = %q, want %q", gotCWD, "/Users/dev/app")
	}

	tree := tv.AccessTree()
	if tree == nil || len(tree.Nodes) == 0 {
		t.Fatal("expected non-empty accessibility tree")
	}
	foundHello := false
	for _, n := range tree.Nodes {
		if n.Label == "Row 1" && n.Value == "hello a11y" {
			foundHello = true
			break
		}
	}
	if !foundHello {
		t.Fatalf("missing virtual terminal Row 1 in AccessTree (nodes=%d)", len(tree.Nodes))
	}

	// Simulate non-zero child exit and verify OnExit + exit banner render.
	mp.Exit(2)
	<-sess.Done()
	ctrl.Refresh()
	tv.StepFrame(16 * time.Millisecond)
	if !gotExit.Load() || exitCode.Load() != 2 {
		t.Fatalf("OnExit = (%v, %d), want (true, 2)", gotExit.Load(), exitCode.Load())
	}

	// Right-click opens default context menu without dev warnings.
	tv.RightClickAt(120, 80)
	tv.StepFrame(16 * time.Millisecond)
	tv.AssertNoDevWarnings(t)
}

func TestThemePalettesLimnAndQuoteShellPath(t *testing.T) {
	t.Parallel()

	for name, th := range map[string]view.Theme{
		"dark":             view.DefaultDarkTheme(),
		"light":            view.DefaultLightTheme(),
		"tokyo-night":      view.TokyoNightTheme(),
		"catppuccin-mocha": view.CatppuccinMochaTheme(),
		"dracula":          view.DraculaTheme(),
		"solarized-dark":   view.SolarizedDarkTheme(),
		"solarized-light":  view.SolarizedLightTheme(),
	} {
		if th.Background.IsZero() || th.Foreground.IsZero() || th.Cursor.IsZero() {
			t.Fatalf("theme %s missing core colors", name)
		}
		for i, c := range th.Palette {
			if c.IsZero() {
				t.Fatalf("theme %s palette[%d] is zero", name, i)
			}
		}
	}

	for _, name := range []string{"tokyo-night", "github-light"} {
		lt, ok := limntheme.ByName(name)
		if !ok {
			t.Fatalf("limn theme %q not found", name)
		}
		th := view.ThemeFromLimn(lt)
		if th.Background.IsZero() || th.Foreground.IsZero() || th.Palette[1].IsZero() || th.Palette[4].IsZero() {
			t.Fatalf("ThemeFromLimn(%q) produced zero colors", name)
		}
	}

	if got := view.QuoteShellPath("/tmp/simple.go"); got != "/tmp/simple.go" {
		t.Fatalf("QuoteShellPath simple = %q", got)
	}
	quoted := view.QuoteShellPath("/tmp/my file.txt")
	if quoted == "/tmp/my file.txt" {
		t.Fatalf("expected spaces to be quoted, got %q", quoted)
	}
}

func TestTerminalConcurrentStreamingRefreshRace(t *testing.T) {
	t.Parallel()

	mp := pty.NewMockPTY()
	var ctrl view.TerminalController
	sess, err := pty.NewSession(mp, pty.SessionOptions{
		ResizeDebounce: -1,
		NotifyInterval: time.Millisecond,
		OnOutput:       ctrl.Refresh,
	})
	if err != nil {
		t.Fatalf("NewSession: %v", err)
	}
	defer sess.Close()

	tv, err := uitest.NewTestRoot(func(c *ui.Ctx) {
		ui.Box(c).Fill().Body(func() {
			view.SessionTerminal(c, sess, view.TerminalOpts{
				TestID:     "race-term",
				Controller: &ctrl,
			}).Fill()
		})
	}, uitest.TestRootOpts{
		Width:   720,
		Height:  400,
		Backend: uitest.BackendSoftware,
	})
	if err != nil {
		t.Fatalf("NewTestRoot: %v", err)
	}
	defer tv.Close()

	tv.StepFrame(16 * time.Millisecond)

	done := make(chan struct{})
	go func() {
		defer close(done)
		for i := range 80 {
			mp.FeedOutputString(fmt.Sprintf("\x1b[32mline %04d\x1b[0m streaming output payload\r\n", i))
			time.Sleep(time.Millisecond)
		}
	}()

	for range 30 {
		tv.StepFrame(16 * time.Millisecond)
		tv.MoveTo(140, 100)
	}
	<-done
	tv.StepFrame(16 * time.Millisecond)
	tv.AssertNoDevWarnings(t)
}

func TestTerminalRebindSessionResetsExitAndSyncsSize(t *testing.T) {
	t.Parallel()

	mp1 := pty.NewMockPTY()
	var ctrl view.TerminalController
	sess1, err := pty.NewSession(mp1, pty.SessionOptions{
		ResizeDebounce: -1,
		NotifyInterval: -1,
		OnOutput:       ctrl.Refresh,
	})
	if err != nil {
		t.Fatalf("NewSession 1: %v", err)
	}
	defer sess1.Close()

	activeSess := ui.NewState(sess1)
	tv, err := uitest.NewTestRoot(func(c *ui.Ctx) {
		s := activeSess.Get(c)
		ui.Box(c).Fill().Body(func() {
			view.SessionTerminal(c, s, view.TerminalOpts{
				TestID:          "rebind-term",
				Controller:      &ctrl,
				DefaultOverlays: true,
			}).Fill()
		})
	}, uitest.TestRootOpts{
		Width:   1040,
		Height:  620,
		Backend: uitest.BackendSoftware,
	})
	if err != nil {
		t.Fatalf("NewTestRoot: %v", err)
	}
	defer tv.Close()

	tv.StepFrame(16 * time.Millisecond)
	wantCols, wantRows := ctrl.Cols(), ctrl.Rows()
	if wantCols <= 80 || wantRows <= 24 {
		t.Fatalf("expected viewport larger than 80x24, got %dx%d", wantCols, wantRows)
	}

	// Exit first session so exit banner appears.
	mp1.Exit(1)
	<-sess1.Done()
	ctrl.Refresh()
	tv.StepFrame(16 * time.Millisecond)
	if _, exited := ctrl.ExitStatus(); !exited {
		t.Fatal("expected first session to report exited")
	}

	// Rebind to a fresh session (simulating pane restart) without changing viewport bounds.
	mp2 := pty.NewMockPTY()
	sess2, err := pty.NewSession(mp2, pty.SessionOptions{
		ResizeDebounce: -1,
		NotifyInterval: -1,
		OnOutput:       ctrl.Refresh,
	})
	if err != nil {
		t.Fatalf("NewSession 2: %v", err)
	}
	defer sess2.Close()

	activeSess.Set(sess2)
	tv.StepFrame(16 * time.Millisecond)

	if _, exited := ctrl.ExitStatus(); exited {
		t.Fatal("expected rebinding to fresh session to clear exited state")
	}
	if gotCols, gotRows := ctrl.Cols(), ctrl.Rows(); gotCols != wantCols || gotRows != wantRows {
		t.Fatalf("rebound session grid = %dx%d, want %dx%d", gotCols, gotRows, wantCols, wantRows)
	}
	resizes := mp2.Resizes()
	if len(resizes) == 0 || resizes[len(resizes)-1].Cols != wantCols || resizes[len(resizes)-1].Rows != wantRows {
		t.Fatalf("rebound MockPTY resizes = %+v, want %dx%d", resizes, wantCols, wantRows)
	}
	tv.AssertNoDevWarnings(t)
}

func TestTerminalNilEngineReusesFallbackOnRebuild(t *testing.T) {
	t.Parallel()

	rev := ui.NewState(0)
	var ctrl view.TerminalController
	tv, err := uitest.NewTestRoot(func(c *ui.Ctx) {
		_ = rev.Get(c)
		ui.Box(c).Fill().Body(func() {
			view.Terminal(c, nil, view.TerminalOpts{
				TestID:     "nil-eng-term",
				Controller: &ctrl,
			}).Fill()
		})
	}, uitest.TestRootOpts{
		Width:   640,
		Height:  320,
		Backend: uitest.BackendNoop,
	})
	if err != nil {
		t.Fatalf("NewTestRoot: %v", err)
	}
	defer tv.Close()

	tv.StepFrame(16 * time.Millisecond)
	ctrl.Resize(70, 20)
	for i := 1; i <= 15; i++ {
		rev.Set(i)
		tv.StepFrame(16 * time.Millisecond)
	}
	if ctrl.Cols() != 70 || ctrl.Rows() != 20 {
		t.Fatalf("expected fallback engine state preserved across rebuilds, got %dx%d", ctrl.Cols(), ctrl.Rows())
	}
	tv.AssertNoDevWarnings(t)
}
