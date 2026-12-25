package view

import (
	"math"
	"runtime"

	"ekesti.dev/etch-terminal/vt"
	"ekesti.dev/etch/sys/input"
	"ekesti.dev/etch/ui"
)

func (ctrl *termCtrl) buildInput() ui.Input {
	return ui.Input{
		OnPointerDown: func(ev *ui.InputEvent) {
			ctrl.handlePointerDown(ev)
		},
		OnPointerMove: func(ev *ui.InputEvent) {
			ctrl.handlePointerMove(ev)
		},
		OnPointerUp: func(ev *ui.InputEvent) {
			ctrl.handlePointerUp(ev)
		},
		OnPointerCancel: func(ev *ui.InputEvent) {
			ctrl.dragActive = false
			ctrl.scrollbarDrag = false
			ctrl.mouseHeld = false
			ev.ReleaseCapture()
		},
		OnPointerHover: func(entered bool, _ *ui.InputEvent) {
			if !entered {
				ctrl.clearHoverLink()
				if ctrl.scrollbarHover {
					ctrl.scrollbarHover = false
					ctrl.requestGridRedraw()
				}
			}
		},
		OnScroll: func(ev *ui.InputEvent) {
			ctrl.handleScroll(ev)
		},
		OnKeyDown: func(ev *ui.InputEvent) {
			ctrl.handleKeyDown(ev)
		},
		OnKeyUp: func(ev *ui.InputEvent) {
			ctrl.handleKeyUp(ev)
		},
		OnTextInput: func(ev *ui.InputEvent) {
			ctrl.handleTextInput(ev)
		},
	}
}

func (ctrl *termCtrl) handlePointerDown(ev *ui.InputEvent) {
	if ctrl.eng == nil {
		return
	}
	ctrl.rootRef.Focus()
	ctrl.refreshSnapshot()
	ctrl.dismissContextMenu()

	// 1. Built-in scrollbar drag/jump.
	if ev.Button == input.ButtonPrimary && !ctrl.opts.HideScrollbar && ctrl.opts.RenderScrollbar == nil &&
		!ctrl.snap.AltScreen && ctrl.snap.ScrollbackLen > 0 && ev.LocalX >= ctrl.viewportW-scrollbarWidth-2 {
		ctrl.scrollbarDrag = true
		ev.SetCapture()
		ctrl.jumpScrollbar(ev.LocalY)
		ev.StopPropagation()
		return
	}

	col, viewRow := ctrl.localPointToCell(ev.LocalX, ev.LocalY)
	bufPos := vt.Pos{Col: col, Row: vt.ViewportToBufferRow(viewRow, ctrl.snap.ScrollOffset)}

	// 2. Application mouse reporting (bypassed when Shift is held!).
	modes := ctrl.snap.Modes
	if modes.MouseTracking() && ev.Mods&input.ModShift == 0 {
		btn := mapMouseButton(ev.Button)
		ctrl.mouseHeld = true
		ctrl.mouseBtn = btn
		ctrl.lastMouseCol = col
		ctrl.lastMouseRow = viewRow
		ev.SetCapture()
		ctrl.sendMouse(vt.MouseEvent{
			Action: vt.MousePress,
			Button: btn,
			Col:    col,
			Row:    viewRow,
			Mod:    toVTMods(ev.Mods),
		})
		ev.StopPropagation()
		return
	}

	// 3. Secondary (right) click behavior.
	if ev.Button == input.ButtonSecondary {
		switch ctrl.opts.RightClickAction {
		case RightClickIgnore:
			return
		case RightClickPaste:
			ctrl.pasteFromClipboard()
		case RightClickCopy:
			ctrl.copySelection()
		case RightClickCopyOrPaste:
			if !ctrl.copySelection() {
				ctrl.pasteFromClipboard()
			}
		default: // RightClickContextMenu
			if ctrl.opts.OnContextMenu != nil {
				ctrl.opts.OnContextMenu(bufPos, ev.LocalX, ev.LocalY)
			}
			if ctrl.opts.RenderContextMenu != nil || ctrl.opts.DefaultOverlays {
				link, hasLink := ctrl.eng.LinkAt(bufPos)
				ctrl.ctxMenuOpen = true
				ctrl.ctxMenuX = ev.LocalX
				ctrl.ctxMenuY = ev.LocalY
				ctrl.ctxMenuPos = bufPos
				ctrl.ctxMenuLink = link
				ctrl.ctxMenuHasLink = hasLink
				ctrl.bumpOverlay()
			}
		}
		ev.StopPropagation()
		return
	}

	// 4. Middle-click paste.
	if ev.Button == input.ButtonMiddle {
		if ctrl.opts.MiddleClickPaste {
			ctrl.pasteFromClipboard()
			ev.StopPropagation()
		}
		return
	}

	if ev.Button != input.ButtonPrimary {
		return
	}

	// 5. Cmd/Ctrl+Click hyperlink activation (OSC 8, URL, file path, custom provider).
	if ctrl.isPrimaryLinkMod(ev.Mods) {
		if link, ok := ctrl.eng.LinkAt(bufPos); ok {
			if ctrl.opts.OnHyperlink != nil {
				ctrl.opts.OnHyperlink(link)
			}
			ev.StopPropagation()
			return
		}
	}

	// 6. Alt+Click on OSC 133 command prompt line to reposition cursor (when not dragging block selection).
	if ev.Mods&input.ModAlt != 0 && ev.Clicks == 1 && !ctrl.snap.AltScreen && ctrl.snap.ScrollOffset == 0 {
		if cmdStart, ok := ctrl.eng.CommandStartPos(); ok && bufPos.Row == ctrl.snap.Cursor.Row && bufPos.Row == cmdStart.Row && bufPos.Col >= cmdStart.Col {
			delta := bufPos.Col - ctrl.snap.Cursor.Col
			if delta != 0 && ev.Mods&input.ModShift == 0 {
				// Start potential block drag, but also allow cursor reposition on click without drag;
				// send cursor arrows immediately if clicking on the active prompt line.
				key := vt.KeyRight
				steps := delta
				if delta < 0 {
					key = vt.KeyLeft
					steps = -delta
				}
				for range steps {
					ctrl.sendKey(vt.KeyEvent{Code: key})
				}
				ctrl.sel.Clear()
				ctrl.requestGridRedraw()
				ev.StopPropagation()
				return
			}
		}
	}

	// 7. Selection start: char / word (double-click) / line (triple-click) / block (Alt+drag).
	ev.SetCapture()
	ctrl.dragActive = true
	ctrl.dragAnchor = bufPos

	switch {
	case ev.Clicks >= 3:
		ctrl.dragMode = vt.SelectionLine
		start, end, ok := ctrl.eng.LineBoundsAt(bufPos.Row)
		if !ok {
			start = vt.Pos{Col: 0, Row: bufPos.Row}
			end = vt.Pos{Col: max(ctrl.snap.Cols-1, 0), Row: bufPos.Row}
		}
		ctrl.sel = vt.Selection{Active: true, Mode: vt.SelectionLine, Anchor: start, Focus: end}
	case ev.Clicks == 2:
		ctrl.dragMode = vt.SelectionWord
		start, end, ok := ctrl.eng.WordBoundsAt(bufPos)
		if !ok {
			start, end = bufPos, bufPos
		}
		ctrl.sel = vt.Selection{Active: true, Mode: vt.SelectionWord, Anchor: start, Focus: end}
	default:
		mode := vt.SelectionChar
		if ev.Mods&input.ModAlt != 0 {
			mode = vt.SelectionBlock
		}
		ctrl.dragMode = mode
		if ev.Mods&input.ModShift != 0 && !ctrl.sel.IsEmpty() {
			ctrl.sel.Mode = mode
			ctrl.sel.Update(bufPos)
		} else {
			ctrl.sel.Start(bufPos, mode)
		}
	}

	ctrl.emitSelectionChange()
	ctrl.requestGridRedraw()
	ev.StopPropagation()
}

func (ctrl *termCtrl) handlePointerMove(ev *ui.InputEvent) {
	if ctrl.eng == nil {
		return
	}
	ctrl.refreshSnapshot()

	if ctrl.scrollbarDrag {
		ctrl.jumpScrollbar(ev.LocalY)
		ev.StopPropagation()
		return
	}

	col, viewRow := ctrl.localPointToCell(ev.LocalX, ev.LocalY)

	// Forward mouse motion to app when tracking motion.
	modes := ctrl.snap.Modes
	if modes.MouseTracking() && ev.Mods&input.ModShift == 0 && modes.WantsMouseMotion(ctrl.mouseHeld) {
		if col != ctrl.lastMouseCol || viewRow != ctrl.lastMouseRow {
			ctrl.lastMouseCol = col
			ctrl.lastMouseRow = viewRow
			btn := vt.MouseNone
			if ctrl.mouseHeld {
				btn = ctrl.mouseBtn
			}
			ctrl.sendMouse(vt.MouseEvent{
				Action: vt.MouseMotion,
				Button: btn,
				Col:    col,
				Row:    viewRow,
				Mod:    toVTMods(ev.Mods),
			})
		}
		if ctrl.mouseHeld {
			ev.StopPropagation()
			return
		}
	}

	if ctrl.dragActive {
		// Drag auto-scroll when pointer goes above or below the viewport.
		if !ctrl.snap.AltScreen {
			if ev.LocalY < ctrl.padding().Top {
				lines := max(int((ctrl.padding().Top-ev.LocalY)/max(ctrl.cellH, 1))+1, 1)
				ctrl.scrollByLines(lines)
				ctrl.refreshSnapshot()
			} else if ev.LocalY > ctrl.viewportH-ctrl.padding().Bottom {
				lines := max(int((ev.LocalY-(ctrl.viewportH-ctrl.padding().Bottom))/max(ctrl.cellH, 1))+1, 1)
				ctrl.scrollByLines(-lines)
				ctrl.refreshSnapshot()
			}
		}

		col, viewRow = ctrl.localPointToCell(ev.LocalX, ev.LocalY)
		bufPos := vt.Pos{Col: col, Row: vt.ViewportToBufferRow(viewRow, ctrl.snap.ScrollOffset)}

		switch ctrl.dragMode {
		case vt.SelectionLine:
			aStart, aEnd, _ := ctrl.eng.LineBoundsAt(ctrl.dragAnchor.Row)
			bStart, bEnd, _ := ctrl.eng.LineBoundsAt(bufPos.Row)
			if bufPos.Row >= ctrl.dragAnchor.Row {
				ctrl.sel = vt.Selection{Active: true, Mode: vt.SelectionLine, Anchor: aStart, Focus: bEnd}
			} else {
				ctrl.sel = vt.Selection{Active: true, Mode: vt.SelectionLine, Anchor: aEnd, Focus: bStart}
			}
		case vt.SelectionWord:
			aStart, aEnd, okA := ctrl.eng.WordBoundsAt(ctrl.dragAnchor)
			bStart, bEnd, okB := ctrl.eng.WordBoundsAt(bufPos)
			if !okA {
				aStart, aEnd = ctrl.dragAnchor, ctrl.dragAnchor
			}
			if !okB {
				bStart, bEnd = bufPos, bufPos
			}
			if bufPos.Compare(ctrl.dragAnchor) >= 0 {
				ctrl.sel = vt.Selection{Active: true, Mode: vt.SelectionWord, Anchor: aStart, Focus: bEnd}
			} else {
				ctrl.sel = vt.Selection{Active: true, Mode: vt.SelectionWord, Anchor: aEnd, Focus: bStart}
			}
		default:
			ctrl.sel.Mode = ctrl.dragMode
			ctrl.sel.Anchor = ctrl.dragAnchor
			ctrl.sel.Focus = bufPos
			ctrl.sel.Active = true
		}

		ctrl.emitSelectionChange()
		ctrl.requestGridRedraw()
		ev.StopPropagation()
		return
	}

	// Update scrollbar hover highlight.
	if !ctrl.opts.HideScrollbar && ctrl.opts.RenderScrollbar == nil && !ctrl.snap.AltScreen && ctrl.snap.ScrollbackLen > 0 {
		overSB := ev.LocalX >= ctrl.viewportW-scrollbarWidth-2
		if overSB != ctrl.scrollbarHover {
			ctrl.scrollbarHover = overSB
			ctrl.requestGridRedraw()
		}
	}

	// Update hyperlink hover underline & pointer cursor state.
	bufPos := vt.Pos{Col: col, Row: vt.ViewportToBufferRow(viewRow, ctrl.snap.ScrollOffset)}
	linkMod := ctrl.isPrimaryLinkMod(ev.Mods)
	link, hasLink := ctrl.eng.LinkAt(bufPos)
	if hasLink && (linkMod || link.Explicit) {
		if !ctrl.hoverLinkActive || ctrl.hoverLink != link || ctrl.hoverLinkMod != linkMod {
			ctrl.hoverLink = link
			ctrl.hoverLinkActive = true
			ctrl.hoverLinkMod = linkMod
			ctrl.bumpOverlay()
			ctrl.requestGridRedraw()
		}
	} else {
		ctrl.clearHoverLink()
	}
}

func (ctrl *termCtrl) handlePointerUp(ev *ui.InputEvent) {
	if ctrl.scrollbarDrag {
		ctrl.scrollbarDrag = false
		ev.ReleaseCapture()
		ctrl.requestGridRedraw()
		ev.StopPropagation()
		return
	}

	if ctrl.mouseHeld {
		ctrl.mouseHeld = false
		col, viewRow := ctrl.localPointToCell(ev.LocalX, ev.LocalY)
		ctrl.sendMouse(vt.MouseEvent{
			Action: vt.MouseRelease,
			Button: mapMouseButton(ev.Button),
			Col:    col,
			Row:    viewRow,
			Mod:    toVTMods(ev.Mods),
		})
		ev.ReleaseCapture()
		ev.StopPropagation()
		return
	}

	if ctrl.dragActive {
		ctrl.dragActive = false
		ev.ReleaseCapture()
		// A single click without drag on char mode clears the 1-cell anchor.
		if ctrl.dragMode == vt.SelectionChar && ev.Clicks <= 1 && ctrl.sel.Anchor == ctrl.sel.Focus {
			ctrl.clearSelection()
		} else if ctrl.opts.CopyOnSelect {
			ctrl.copySelection()
		}
		ctrl.syncCursorState(false)
		ev.StopPropagation()
	}
}

func (ctrl *termCtrl) clearHoverLink() {
	if !ctrl.hoverLinkActive {
		return
	}
	ctrl.hoverLinkActive = false
	ctrl.hoverLinkMod = false
	ctrl.hoverLink = vt.LinkSpan{}
	ctrl.bumpOverlay()
	ctrl.requestGridRedraw()
}

func (ctrl *termCtrl) jumpScrollbar(localY float32) {
	if ctrl.eng == nil || ctrl.snap.ScrollbackLen <= 0 || ctrl.viewportH <= 4 {
		return
	}
	frac := clamp01f((localY - 2) / max(ctrl.viewportH-4, 1))
	// frac=0 at top -> ScrollbackLen; frac=1 at bottom -> 0.
	offset := int(math.Round(float64((1 - frac) * float32(ctrl.snap.ScrollbackLen))))
	ctrl.setScrollOffset(offset)
}

func (ctrl *termCtrl) handleScroll(ev *ui.InputEvent) {
	if ctrl.eng == nil || ev.DY == 0 {
		return
	}
	ctrl.refreshSnapshot()

	// 1. Cmd/Ctrl+Wheel zoom.
	if ctrl.isPrimaryLinkMod(ev.Mods) && ctrl.opts.OnZoom != nil {
		delta := float32(1)
		if ev.DY > 0 {
			delta = -1
		}
		ctrl.opts.OnZoom(delta)
		ev.StopPropagation()
		return
	}

	// Compute scroll line delta:
	// In Etch, DY < 0 scrolls UP (toward older history -> positive ScrollOffset delta),
	// and DY > 0 scrolls DOWN (toward live bottom -> negative ScrollOffset delta).
	mult := ctrl.opts.ScrollMultiplier
	if mult.Discrete <= 0 {
		mult.Discrete = 3
	}
	if mult.Precision <= 0 {
		mult.Precision = 1
	}

	var deltaLinesFloat float32
	if ev.Precise {
		deltaLinesFloat = (-ev.DY * mult.Precision) / max(ctrl.cellH, 1)
	} else {
		steps := float32(1)
		if math.Abs(float64(ev.DY)) >= 12 {
			steps = float32(math.Round(math.Abs(float64(ev.DY)) / 24.0))
			if steps < 1 {
				steps = 1
			}
		}
		if ev.DY < 0 {
			deltaLinesFloat = steps * mult.Discrete
		} else {
			deltaLinesFloat = -steps * mult.Discrete
		}
	}

	ctrl.scrollFrac += deltaLinesFloat
	lines := int(ctrl.scrollFrac)
	if lines == 0 {
		if !ev.Precise {
			if ev.DY < 0 {
				lines = 1
			} else {
				lines = -1
			}
			ctrl.scrollFrac = 0
		} else {
			ev.StopPropagation()
			return
		}
	} else {
		ctrl.scrollFrac -= float32(lines)
	}

	col, viewRow := ctrl.localPointToCell(ev.LocalX, ev.LocalY)
	modes := ctrl.snap.Modes

	// 2. App mouse reporting wheel events (bypassed with Shift).
	if modes.MouseTracking() && ev.Mods&input.ModShift == 0 {
		btn := vt.MouseWheelUp
		count := lines
		if lines < 0 {
			btn = vt.MouseWheelDown
			count = -lines
		}
		count = min(max(count, 1), 10)
		for range count {
			ctrl.sendMouse(vt.MouseEvent{
				Action: vt.MouseWheel,
				Button: btn,
				Col:    col,
				Row:    viewRow,
				Mod:    toVTMods(ev.Mods),
			})
		}
		ev.StopPropagation()
		return
	}

	// 3. Smart alt-screen wheel-to-Up/Down arrows (when app didn't enable mouse tracking).
	if ctrl.snap.AltScreen {
		key := vt.KeyUp
		count := lines
		if lines < 0 {
			key = vt.KeyDown
			count = -lines
		}
		count = min(max(count, 1), 10)
		for range count {
			ctrl.sendKey(vt.KeyEvent{Code: key})
		}
		ev.StopPropagation()
		return
	}

	// 4. Main screen scrollback.
	ctrl.scrollByLines(lines)
	ev.StopPropagation()
}

func (ctrl *termCtrl) handleKeyDown(ev *ui.InputEvent) {
	if ctrl.eng == nil {
		return
	}

	// User pre-hook can intercept any key event.
	if ctrl.opts.OnKey != nil && ctrl.opts.OnKey(ev) {
		ev.StopPropagation()
		ev.PreventDefault()
		return
	}

	// Dismiss context menu on Escape.
	if ctrl.ctxMenuOpen && ev.Key == input.KeyEscape {
		ctrl.dismissContextMenu()
		ev.StopPropagation()
		ev.PreventDefault()
		return
	}

	// Close search bar on Escape when open.
	if ctrl.searchOpen && ev.Key == input.KeyEscape {
		ctrl.closeSearch()
		ev.StopPropagation()
		ev.PreventDefault()
		return
	}

	// 1. Custom user keybinds take precedence.
	if ctrl.dispatchKeybinds(ctrl.opts.Keybinds, ev) {
		ev.StopPropagation()
		ev.PreventDefault()
		return
	}

	// 2. Default platform keybinds (copy/paste/select-all/clear/search/scroll/zoom).
	if ctrl.dispatchDefaultKeybinds(ev) {
		ev.StopPropagation()
		ev.PreventDefault()
		return
	}

	if ctrl.opts.ReadOnly {
		return
	}

	// If IME composition is active, let the OS IME handle normal keys.
	if ctrl.ime.hasMarked() {
		return
	}

	// 3. macOS native terminal editing chords (matching See & Ghostty).
	if isMacOS() && ctrl.handleMacEditingChord(ev) {
		ctrl.jumpToBottomIfConfigured()
		ctrl.resetCursorBlink()
		ev.StopPropagation()
		ev.PreventDefault()
		return
	}

	// 4. Option-as-Alt handling on macOS.
	if isMacOS() && ev.Mods&input.ModAlt != 0 && ev.Mods&input.ModSuper == 0 && !ctrl.optionTreatedAsAlt(ev.Code) {
		// Allow OS Option-composed characters to arrive via OnTextInput.
		if ev.Key >= input.KeyA && ev.Key <= input.KeyZ || ev.Key >= input.Key0 && ev.Key <= input.Key9 {
			if ev.Mods&input.ModCtrl == 0 {
				return
			}
		}
	}

	// 5. Special keys & modified chords (Ctrl+X, Alt+X, arrows, function keys, Enter, Tab, Backspace, etc.).
	vtKey, isSpecial := mapInputKeyToVT(ev.Key)
	hasCtrlOrAlt := ev.Mods&(input.ModCtrl|input.ModAlt) != 0
	hasSuper := ev.Mods&input.ModSuper != 0

	// Don't forward unhandled Cmd+... macOS window shortcuts into the PTY.
	if isMacOS() && hasSuper {
		return
	}

	if isSpecial || hasCtrlOrAlt {
		ctrl.jumpToBottomIfConfigured()
		ctrl.clearSelection()

		// Standard Home/End SS3 behavior when unmodified (matching See).
		if !hasCtrlOrAlt && ev.Mods&input.ModShift == 0 {
			switch ev.Key {
			case input.KeyHome:
				ctrl.sendRaw([]byte("\x1bOH"))
				ctrl.resetCursorBlink()
				ev.StopPropagation()
				ev.PreventDefault()
				return
			case input.KeyEnd:
				ctrl.sendRaw([]byte("\x1bOF"))
				ctrl.resetCursorBlink()
				ev.StopPropagation()
				ev.PreventDefault()
				return
			}
		}

		// Plain Space without modifiers can pass through OnTextInput or send directly;
		// send directly here and PreventDefault so it is never doubled.
		kev := vt.KeyEvent{
			Code:   vtKey,
			Text:   ev.Text,
			Mod:    toVTMods(ev.Mods),
			Repeat: ev.Repeat,
		}
		if hasCtrlOrAlt {
			// Ensure Ctrl/Alt chords encode via key code rather than raw text.
			kev.Text = ""
		}
		ctrl.sendKey(kev)
		ctrl.resetCursorBlink()
		ev.StopPropagation()
		ev.PreventDefault()
		return
	}

	// Plain printable keys without Ctrl/Alt/Super arrive via OnTextInput (which
	// handles keyboard layouts, dead keys, and IME cleanly).
}

func (ctrl *termCtrl) handleKeyUp(ev *ui.InputEvent) {
	if ctrl.eng == nil || ctrl.opts.ReadOnly || ctrl.ime.hasMarked() {
		return
	}
	// Forward key release events for Kitty keyboard protocol (vt.EncodeKey
	// returns nil when Kitty release reporting is inactive).
	vtKey, ok := mapInputKeyToVT(ev.Key)
	if !ok {
		return
	}
	seq := ctrl.eng.EncodeKey(vt.KeyEvent{
		Code:    vtKey,
		Mod:     toVTMods(ev.Mods),
		Release: true,
	})
	if len(seq) > 0 {
		ctrl.sendRaw(seq)
	}
}

func (ctrl *termCtrl) handleTextInput(ev *ui.InputEvent) {
	if ctrl.eng == nil || ctrl.opts.ReadOnly || ev.Text == "" {
		return
	}
	ctrl.ime.clearMarked()
	ctrl.jumpToBottomIfConfigured()
	ctrl.clearSelection()
	ctrl.sendText(ev.Text)
	ctrl.resetCursorBlink()
	ev.StopPropagation()
	ev.PreventDefault()
}

func (ctrl *termCtrl) optionTreatedAsAlt(code input.KeyCode) bool {
	switch ctrl.opts.OptionAsAlt {
	case OptionAsAltBoth:
		return true
	case OptionAsAltLeft:
		return code != input.CodeAltRight
	case OptionAsAltRight:
		return code == input.CodeAltRight
	default:
		return false
	}
}

func (ctrl *termCtrl) handleMacEditingChord(ev *ui.InputEvent) bool {
	if ev.Mods&input.ModSuper == 0 || ev.Mods&(input.ModCtrl|input.ModAlt) != 0 {
		return false
	}
	shift := ev.Mods&input.ModShift != 0
	switch ev.Key {
	case input.KeyLeft:
		if shift {
			ctrl.sendRaw([]byte("\x1b[1;2H"))
		} else {
			ctrl.sendRaw([]byte("\x1bOH"))
		}
		return true
	case input.KeyRight:
		if shift {
			ctrl.sendRaw([]byte("\x1b[1;2F"))
		} else {
			ctrl.sendRaw([]byte("\x1bOF"))
		}
		return true
	case input.KeyBackspace:
		if !shift {
			ctrl.sendRaw([]byte{0x15}) // Ctrl+U: kill to start of line
			return true
		}
	case input.KeyDelete:
		if !shift {
			ctrl.sendRaw([]byte{0x0b}) // Ctrl+K: kill to end of line
			return true
		}
	}
	return false
}

func (ctrl *termCtrl) dispatchKeybinds(binds []Keybind, ev *ui.InputEvent) bool {
	for _, kb := range binds {
		if kb.Key != ev.Key || kb.Mods != ev.Mods {
			continue
		}
		if kb.Handler != nil {
			performed := kb.Handler()
			if performed || !kb.Performable {
				return true
			}
			return false
		}
		performed := ctrl.performAction(kb.Action)
		if performed || !kb.Performable {
			return true
		}
		return false
	}
	return false
}

func (ctrl *termCtrl) dispatchDefaultKeybinds(ev *ui.InputEvent) bool {
	mac := isMacOS()
	win := runtime.GOOS == "windows"
	mods := ev.Mods

	if mac {
		// Cmd shortcuts on macOS.
		if mods == input.ModSuper {
			switch ev.Key {
			case input.KeyC:
				_ = ctrl.performAction(ActionCopy)
				return true
			case input.KeyV:
				return ctrl.performAction(ActionPaste)
			case input.KeyA:
				return ctrl.performAction(ActionSelectAll)
			case input.KeyK:
				return ctrl.performAction(ActionClearScreen)
			case input.KeyF:
				return ctrl.performAction(ActionOpenSearch)
			case input.KeyG:
				return ctrl.performAction(ActionFindNext)
			case input.KeyHome:
				return ctrl.performAction(ActionScrollTop)
			case input.KeyEnd:
				return ctrl.performAction(ActionScrollBottom)
			case input.KeyPageUp:
				return ctrl.performAction(ActionScrollPageUp)
			case input.KeyPageDown:
				return ctrl.performAction(ActionScrollPageDown)
			case input.KeyUp:
				return ctrl.performAction(ActionPrevPrompt)
			case input.KeyDown:
				return ctrl.performAction(ActionNextPrompt)
			case input.KeyEqual:
				return ctrl.performAction(ActionZoomIn)
			case input.KeyMinus:
				return ctrl.performAction(ActionZoomOut)
			case input.Key0:
				return ctrl.performAction(ActionZoomReset)
			}
		}
		if mods == input.ModSuper|input.ModShift {
			switch ev.Key {
			case input.KeyG:
				return ctrl.performAction(ActionFindPrev)
			}
		}
		// Also support Ctrl+Shift+C / Ctrl+Shift+V cross-platform convenience.
		if mods == input.ModCtrl|input.ModShift {
			switch ev.Key {
			case input.KeyC:
				_ = ctrl.performAction(ActionCopy)
				return true
			case input.KeyV:
				return ctrl.performAction(ActionPaste)
			case input.KeyF:
				return ctrl.performAction(ActionOpenSearch)
			}
		}
		return false
	}

	// Non-macOS (Linux / Windows): Ctrl+Shift shortcuts.
	if mods == input.ModCtrl|input.ModShift {
		switch ev.Key {
		case input.KeyC:
			_ = ctrl.performAction(ActionCopy)
			return true
		case input.KeyV:
			return ctrl.performAction(ActionPaste)
		case input.KeyA:
			return ctrl.performAction(ActionSelectAll)
		case input.KeyK:
			return ctrl.performAction(ActionClearScreen)
		case input.KeyF:
			return ctrl.performAction(ActionOpenSearch)
		case input.KeyUp:
			return ctrl.performAction(ActionPrevPrompt)
		case input.KeyDown:
			return ctrl.performAction(ActionNextPrompt)
		}
	}
	if mods == input.ModShift {
		switch ev.Key {
		case input.KeyPageUp:
			return ctrl.performAction(ActionScrollPageUp)
		case input.KeyPageDown:
			return ctrl.performAction(ActionScrollPageDown)
		case input.KeyHome:
			return ctrl.performAction(ActionScrollTop)
		case input.KeyEnd:
			return ctrl.performAction(ActionScrollBottom)
		}
	}
	if mods == input.ModCtrl {
		switch ev.Key {
		case input.KeyEqual:
			return ctrl.performAction(ActionZoomIn)
		case input.KeyMinus:
			return ctrl.performAction(ActionZoomOut)
		case input.Key0:
			return ctrl.performAction(ActionZoomReset)
		case input.KeyC:
			// Windows performable Ctrl+C: copy if selection exists, else send SIGINT (0x03).
			if win && !ctrl.sel.IsEmpty() {
				return ctrl.performAction(ActionCopy)
			}
		}
	}
	return false
}

func (ctrl *termCtrl) performAction(act KeyAction) bool {
	ctrl.refreshSnapshot()
	page := max(ctrl.snap.Rows-1, 1)
	switch act {
	case ActionCopy:
		return ctrl.copySelection()
	case ActionPaste:
		ctrl.pasteFromClipboard()
		return true
	case ActionSelectAll:
		ctrl.selectAll()
		return true
	case ActionClearScreen:
		ctrl.clearScreen()
		return true
	case ActionOpenSearch:
		ctrl.openSearch("")
		return true
	case ActionCloseSearch:
		ctrl.closeSearch()
		return true
	case ActionFindNext:
		return ctrl.findNext()
	case ActionFindPrev:
		return ctrl.findPrev()
	case ActionScrollPageUp:
		if ctrl.snap.AltScreen {
			return false
		}
		ctrl.scrollByLines(page)
		return true
	case ActionScrollPageDown:
		if ctrl.snap.AltScreen {
			return false
		}
		ctrl.scrollByLines(-page)
		return true
	case ActionScrollLineUp:
		if ctrl.snap.AltScreen {
			return false
		}
		ctrl.scrollByLines(1)
		return true
	case ActionScrollLineDown:
		if ctrl.snap.AltScreen {
			return false
		}
		ctrl.scrollByLines(-1)
		return true
	case ActionScrollTop:
		if ctrl.snap.AltScreen {
			return false
		}
		ctrl.setScrollOffset(ctrl.snap.ScrollbackLen)
		return true
	case ActionScrollBottom:
		if ctrl.snap.AltScreen {
			return false
		}
		ctrl.scrollToBottom()
		return true
	case ActionPrevPrompt:
		return ctrl.jumpToPrompt(-1)
	case ActionNextPrompt:
		return ctrl.jumpToPrompt(1)
	case ActionZoomIn:
		if ctrl.opts.OnZoom != nil {
			ctrl.opts.OnZoom(1)
			return true
		}
		return false
	case ActionZoomOut:
		if ctrl.opts.OnZoom != nil {
			ctrl.opts.OnZoom(-1)
			return true
		}
		return false
	case ActionZoomReset:
		if ctrl.opts.OnZoom != nil {
			ctrl.opts.OnZoom(0)
			return true
		}
		return false
	default:
		return false
	}
}

func mapMouseButton(btn int) vt.MouseButton {
	switch btn {
	case input.ButtonPrimary:
		return vt.MouseLeft
	case input.ButtonMiddle:
		return vt.MouseMiddle
	case input.ButtonSecondary:
		return vt.MouseRight
	default:
		return vt.MouseNone
	}
}

func toVTMods(m input.Modifiers) vt.Mod {
	var out vt.Mod
	if m&input.ModShift != 0 {
		out |= vt.ModShift
	}
	if m&input.ModAlt != 0 {
		out |= vt.ModAlt
	}
	if m&input.ModCtrl != 0 {
		out |= vt.ModCtrl
	}
	if m&input.ModSuper != 0 {
		out |= vt.ModSuper
	}
	return out
}

// mapInputKeyToVT maps an Etch sys/input.Key to a vt.KeyCode, returning
// isSpecial=true for non-printable navigation/control/function keys.
func mapInputKeyToVT(k input.Key) (code vt.KeyCode, isSpecial bool) {
	switch k {
	case input.KeyEnter:
		return vt.KeyEnter, true
	case input.KeyEscape:
		return vt.KeyEscape, true
	case input.KeyBackspace:
		return vt.KeyBackspace, true
	case input.KeyTab:
		return vt.KeyTab, true
	case input.KeySpace:
		return vt.KeySpace, false
	case input.KeyDelete:
		return vt.KeyDelete, true
	case input.KeyInsert:
		return vt.KeyInsert, true
	case input.KeyHome:
		return vt.KeyHome, true
	case input.KeyEnd:
		return vt.KeyEnd, true
	case input.KeyPageUp:
		return vt.KeyPgUp, true
	case input.KeyPageDown:
		return vt.KeyPgDown, true
	case input.KeyLeft:
		return vt.KeyLeft, true
	case input.KeyRight:
		return vt.KeyRight, true
	case input.KeyUp:
		return vt.KeyUp, true
	case input.KeyDown:
		return vt.KeyDown, true
	case input.KeyF1:
		return vt.KeyF1, true
	case input.KeyF2:
		return vt.KeyF2, true
	case input.KeyF3:
		return vt.KeyF3, true
	case input.KeyF4:
		return vt.KeyF4, true
	case input.KeyF5:
		return vt.KeyF5, true
	case input.KeyF6:
		return vt.KeyF6, true
	case input.KeyF7:
		return vt.KeyF7, true
	case input.KeyF8:
		return vt.KeyF8, true
	case input.KeyF9:
		return vt.KeyF9, true
	case input.KeyF10:
		return vt.KeyF10, true
	case input.KeyF11:
		return vt.KeyF11, true
	case input.KeyF12:
		return vt.KeyF12, true
	case input.KeyMinus:
		return '-', false
	case input.KeyEqual:
		return '=', false
	case input.KeyComma:
		return ',', false
	case input.KeyPeriod:
		return '.', false
	case input.KeySlash:
		return '/', false
	case input.KeySemicolon:
		return ';', false
	case input.KeyQuote:
		return '\'', false
	case input.KeyBracketLeft:
		return '[', false
	case input.KeyBracketRight:
		return ']', false
	case input.KeyBackslash:
		return '\\', false
	case input.KeyBackquote:
		return '`', false
	}
	if k >= input.KeyA && k <= input.KeyZ {
		return vt.KeyCode('a' + (k - input.KeyA)), false
	}
	if k >= input.Key0 && k <= input.Key9 {
		return vt.KeyCode('0' + (k - input.Key0)), false
	}
	return 0, false
}
