package view

import (
	"unicode/utf16"

	"ekesti.dev/etch/gfx/geom"
	"ekesti.dev/etch/sys/input"
)

// termIME adapts the terminal view to Etch's sys/input.TextInputClient for
// dead keys and CJK/emoji IME composition with live preedit overlay positioning
// anchored directly to the terminal cursor cell.
type termIME struct {
	ctrl   *termCtrl
	marked string
	sel    input.TextRange // UTF-16 offsets within marked
}

var _ input.TextInputClient = (*termIME)(nil)

func (im *termIME) hasMarked() bool {
	return im != nil && im.marked != ""
}

func (im *termIME) clearMarked() {
	if im == nil {
		return
	}
	im.marked = ""
	im.sel = input.TextRange{}
	if im.ctrl != nil {
		im.ctrl.imeMarked.Store(false)
	}
}

func utf16Len(s string) int {
	n := 0
	for _, r := range s {
		n += utf16.RuneLen(r)
	}
	return n
}

func (im *termIME) TextForRange(r input.TextRange) (string, input.TextRange) {
	if im == nil || im.marked == "" {
		return "", input.TextRange{}
	}
	n16 := utf16Len(im.marked)
	nr := input.NormalizeTextRange(r)
	if nr.Start > n16 {
		nr.Start = n16
	}
	if nr.End > n16 {
		nr.End = n16
	}
	b0 := input.UTF16ByteOffset(im.marked, nr.Start)
	b1 := input.UTF16ByteOffset(im.marked, nr.End)
	return im.marked[b0:b1], nr
}

func (im *termIME) Selection() input.TextSelection {
	if im == nil || im.marked == "" {
		return input.TextSelection{}
	}
	return input.TextSelection{Range: im.sel}
}

func (im *termIME) MarkedRange() (input.TextRange, bool) {
	if im == nil || im.marked == "" {
		return input.TextRange{}, false
	}
	return input.TextRange{Start: 0, End: utf16Len(im.marked)}, true
}

func (im *termIME) ReplaceText(_ *input.TextRange, text string) {
	if im == nil || im.ctrl == nil {
		return
	}
	im.clearMarked()
	if text != "" && !im.ctrl.opts.ReadOnly {
		im.ctrl.jumpToBottomIfConfigured()
		im.ctrl.sendText(text)
	}
	im.ctrl.resetCursorBlink()
	im.ctrl.requestGridRedraw()
}

func (im *termIME) SetMarkedText(_ *input.TextRange, text string, sel input.TextRange) {
	if im == nil || im.ctrl == nil {
		return
	}
	if im.ctrl.opts.ReadOnly {
		return
	}
	im.marked = text
	im.ctrl.imeMarked.Store(text != "")
	n16 := utf16Len(text)
	nr := input.NormalizeTextRange(sel)
	if nr.Start > n16 {
		nr.Start = n16
	}
	if nr.End > n16 {
		nr.End = n16
	}
	im.sel = nr
	im.ctrl.syncCursorState(false)
	im.ctrl.requestGridRedraw()
}

func (im *termIME) UnmarkText() {
	if im == nil || im.ctrl == nil {
		return
	}
	if im.marked != "" {
		committed := im.marked
		im.clearMarked()
		if !im.ctrl.opts.ReadOnly {
			im.ctrl.jumpToBottomIfConfigured()
			im.ctrl.sendText(committed)
		}
		im.ctrl.resetCursorBlink()
		im.ctrl.requestGridRedraw()
	}
}

func (im *termIME) BoundsForRange(r input.TextRange) (geom.RectF, input.TextRange, bool) {
	if im == nil || im.ctrl == nil {
		return geom.RectF{}, r, false
	}
	rect, ok := im.ctrl.cursorLocalRect()
	if !ok {
		return geom.RectF{}, r, false
	}
	nr := input.NormalizeTextRange(r)
	if im.marked != "" {
		w := float64(max(nr.End-nr.Start, 1)) * float64(im.ctrl.charW)
		rect.X += float64(nr.Start) * float64(im.ctrl.charW)
		rect.W = max(w, float64(im.ctrl.charW))
	}
	return rect, nr, true
}

func (im *termIME) IndexForPoint(x, y float64) (int, bool) {
	if im == nil || im.ctrl == nil || im.marked == "" {
		return 0, false
	}
	rect, ok := im.ctrl.cursorLocalRect()
	if !ok || im.ctrl.charW <= 0 {
		return 0, false
	}
	idx := int((x - rect.X) / float64(im.ctrl.charW))
	n16 := utf16Len(im.marked)
	if idx < 0 {
		idx = 0
	}
	if idx > n16 {
		idx = n16
	}
	return idx, true
}
