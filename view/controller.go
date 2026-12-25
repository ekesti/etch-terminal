package view

import (
	"ekesti.dev/etch-terminal/pty"
	"ekesti.dev/etch-terminal/vt"
)

// TerminalController is a zero-value embeddable handle exposing live terminal
// geometry, scrollback, selection, search, focus, bell, and refresh controls
// for a bound Terminal view. Pass via TerminalOpts{Controller: &ctrl}.
type TerminalController struct {
	ctrl *termCtrl
}

func (tc *TerminalController) bind(c *termCtrl) {
	if tc != nil {
		tc.ctrl = c
	}
}

// Refresh notifies the Terminal view that its vt.Engine or pty.Session has new
// output or state changes. Safe to call from any goroutine (including directly
// as pty.SessionOptions.OnOutput).
func (tc *TerminalController) Refresh() {
	if tc != nil && tc.ctrl != nil {
		tc.ctrl.notifyEngineChanged()
	}
}

// Focus gives keyboard focus to the bound Terminal. Safe from any goroutine.
func (tc *TerminalController) Focus() {
	if tc != nil && tc.ctrl != nil {
		tc.ctrl.rootRef.Focus()
	}
}

// Blur removes keyboard focus from the bound Terminal. Safe from any goroutine.
func (tc *TerminalController) Blur() {
	if tc != nil && tc.ctrl != nil {
		tc.ctrl.rootRef.Blur()
	}
}

// Cols returns the current terminal column count.
func (tc *TerminalController) Cols() int {
	if tc == nil || tc.ctrl == nil || tc.ctrl.eng == nil {
		return 0
	}
	cols, _ := tc.ctrl.eng.Size()
	return cols
}

// Rows returns the current terminal row count.
func (tc *TerminalController) Rows() int {
	if tc == nil || tc.ctrl == nil || tc.ctrl.eng == nil {
		return 0
	}
	_, rows := tc.ctrl.eng.Size()
	return rows
}

// CellSize returns the measured monospace cell width and height in DIPs.
func (tc *TerminalController) CellSize() (width, height float32) {
	if tc == nil || tc.ctrl == nil {
		return 0, 0
	}
	return tc.ctrl.charW, tc.ctrl.cellH
}

// Resize explicitly resizes the bound Session or vt.Engine to cols x rows.
func (tc *TerminalController) Resize(cols, rows int) {
	if tc != nil && tc.ctrl != nil {
		tc.ctrl.resizeGrid(cols, rows, true)
	}
}

// ScrollOffset returns the number of lines scrolled back into history (0 = live bottom).
func (tc *TerminalController) ScrollOffset() int {
	if tc == nil || tc.ctrl == nil || tc.ctrl.eng == nil {
		return 0
	}
	return tc.ctrl.eng.ScrollOffset()
}

// ScrollbackLen returns the total number of retained scrollback lines.
func (tc *TerminalController) ScrollbackLen() int {
	if tc == nil || tc.ctrl == nil || tc.ctrl.eng == nil {
		return 0
	}
	return tc.ctrl.eng.ScrollbackLen()
}

// IsAtBottom reports whether the viewport is pinned to the live bottom (ScrollOffset == 0).
func (tc *TerminalController) IsAtBottom() bool {
	return tc.ScrollOffset() == 0
}

// AutoFollow reports whether the viewport is following live output at the bottom.
func (tc *TerminalController) AutoFollow() bool {
	return tc.IsAtBottom()
}

// SetAutoFollow pins the viewport to the live bottom when enabled is true, or
// pauses auto-follow by scrolling up 1 line into history when false and
// scrollback is available.
func (tc *TerminalController) SetAutoFollow(enabled bool) {
	if tc == nil || tc.ctrl == nil || tc.ctrl.eng == nil {
		return
	}
	if enabled {
		tc.ctrl.scrollToBottom()
	} else if tc.ctrl.eng.ScrollOffset() == 0 && tc.ctrl.eng.ScrollbackLen() > 0 {
		tc.ctrl.scrollByLines(1)
	}
}

// ScrollTo sets the viewport scrollback offset in lines (0 = live bottom).
func (tc *TerminalController) ScrollTo(lines int) {
	if tc != nil && tc.ctrl != nil {
		tc.ctrl.setScrollOffset(lines)
	}
}

// ScrollBy adjusts the viewport scrollback offset by delta lines (positive
// scrolls up into history, negative scrolls down toward live bottom).
func (tc *TerminalController) ScrollBy(delta int) {
	if tc != nil && tc.ctrl != nil {
		tc.ctrl.scrollByLines(delta)
	}
}

// ScrollToBottom jumps to the live bottom of the terminal and re-enables sticky follow.
func (tc *TerminalController) ScrollToBottom() {
	if tc != nil && tc.ctrl != nil {
		tc.ctrl.scrollToBottom()
	}
}

// JumpToPrevPrompt scrolls to the previous OSC 133 prompt mark above the current viewport.
func (tc *TerminalController) JumpToPrevPrompt() bool {
	if tc == nil || tc.ctrl == nil {
		return false
	}
	return tc.ctrl.jumpToPrompt(-1)
}

// JumpToNextPrompt scrolls to the next OSC 133 prompt mark below the current viewport.
func (tc *TerminalController) JumpToNextPrompt() bool {
	if tc == nil || tc.ctrl == nil {
		return false
	}
	return tc.ctrl.jumpToPrompt(1)
}

// Selection returns the current terminal selection state.
func (tc *TerminalController) Selection() vt.Selection {
	if tc == nil || tc.ctrl == nil {
		return vt.Selection{}
	}
	return tc.ctrl.sel
}

// SelectedText returns the currently selected text, honoring CopyVisibleOnly.
func (tc *TerminalController) SelectedText() string {
	if tc == nil || tc.ctrl == nil {
		return ""
	}
	return tc.ctrl.selectedText()
}

// SelectAll selects all content across scrollback and the live screen.
func (tc *TerminalController) SelectAll() {
	if tc != nil && tc.ctrl != nil {
		tc.ctrl.selectAll()
	}
}

// ClearSelection clears any active text selection.
func (tc *TerminalController) ClearSelection() {
	if tc != nil && tc.ctrl != nil {
		tc.ctrl.clearSelection()
	}
}

// CopySelection copies the active selection to the clipboard and returns true if non-empty.
func (tc *TerminalController) CopySelection() bool {
	if tc == nil || tc.ctrl == nil {
		return false
	}
	return tc.ctrl.copySelection()
}

// Paste pastes text into the terminal (honoring bracketed paste and OnPaste).
func (tc *TerminalController) Paste(text string) {
	if tc != nil && tc.ctrl != nil {
		tc.ctrl.pasteText(text)
	}
}

// OpenSearch opens the search overlay (optionally seeding an initial query).
func (tc *TerminalController) OpenSearch(initialQuery string) {
	if tc != nil && tc.ctrl != nil {
		tc.ctrl.openSearch(initialQuery)
	}
}

// CloseSearch closes the search overlay and clears active search highlights.
func (tc *TerminalController) CloseSearch() {
	if tc != nil && tc.ctrl != nil {
		tc.ctrl.closeSearch()
	}
}

// Search executes a plain-text or regex search across scrollback and live rows
// and scrolls the active match into view.
func (tc *TerminalController) Search(query string, opts vt.SearchOptions) (vt.SearchStatus, error) {
	if tc == nil || tc.ctrl == nil {
		return vt.SearchStatus{}, nil
	}
	tc.ctrl.runSearch(query, opts, true)
	return tc.ctrl.search, tc.ctrl.searchErr
}

// SearchStatus returns the latest search matches and active match index.
func (tc *TerminalController) SearchStatus() vt.SearchStatus {
	if tc == nil || tc.ctrl == nil {
		return vt.SearchStatus{}
	}
	return tc.ctrl.search
}

// FindNext navigates to the next search match and scrolls it into view.
func (tc *TerminalController) FindNext() bool {
	if tc == nil || tc.ctrl == nil {
		return false
	}
	return tc.ctrl.findNext()
}

// FindPrev navigates to the previous search match and scrolls it into view.
func (tc *TerminalController) FindPrev() bool {
	if tc == nil || tc.ctrl == nil {
		return false
	}
	return tc.ctrl.findPrev()
}

// ClearScreen clears scrollback and rows above the cursor on the main screen.
func (tc *TerminalController) ClearScreen() {
	if tc != nil && tc.ctrl != nil {
		tc.ctrl.clearScreen()
	}
}

// ClearScrollback clears retained scrollback history.
func (tc *TerminalController) ClearScrollback() {
	if tc != nil && tc.ctrl != nil && tc.ctrl.eng != nil {
		tc.ctrl.eng.ClearScrollback()
		tc.ctrl.requestGridRedraw()
	}
}

// Reset performs a full terminal reset.
func (tc *TerminalController) Reset() {
	if tc != nil && tc.ctrl != nil && tc.ctrl.eng != nil {
		tc.ctrl.eng.Reset()
		tc.ctrl.sel.Clear()
		tc.ctrl.notifyEngineChanged()
	}
}

// TriggerBell fires a visual bell flash (if enabled) and invokes OnBell.
func (tc *TerminalController) TriggerBell() {
	if tc != nil && tc.ctrl != nil {
		tc.ctrl.triggerBell()
	}
}

// Title returns the latest OSC window title.
func (tc *TerminalController) Title() string {
	if tc == nil || tc.ctrl == nil || tc.ctrl.eng == nil {
		return ""
	}
	return tc.ctrl.eng.Title()
}

// CWD returns the raw OSC 7 working directory string.
func (tc *TerminalController) CWD() string {
	if tc == nil || tc.ctrl == nil || tc.ctrl.eng == nil {
		return ""
	}
	return tc.ctrl.eng.CWD()
}

// Dir returns the decoded local working directory path from OSC 7.
func (tc *TerminalController) Dir() string {
	if tc == nil || tc.ctrl == nil || tc.ctrl.eng == nil {
		return ""
	}
	return tc.ctrl.eng.Dir()
}

// ShellStatus returns the OSC 133 shell execution status and last exit code.
func (tc *TerminalController) ShellStatus() (vt.ShellStatus, int, bool) {
	if tc == nil || tc.ctrl == nil || tc.ctrl.eng == nil {
		return vt.ShellUnknown, 0, false
	}
	return tc.ctrl.eng.ShellStatus()
}

// ExitStatus returns the bound PTY session's exit status, if exited.
func (tc *TerminalController) ExitStatus() (pty.ExitStatus, bool) {
	if tc == nil || tc.ctrl == nil {
		return pty.ExitStatus{}, false
	}
	if tc.ctrl.sess != nil {
		return tc.ctrl.sess.ExitStatus()
	}
	return tc.ctrl.exitSnapshot()
}
