package vt

import (
	"strings"
	"unicode"
)

// SelectionMode controls how a terminal selection expands and extracts text.
type SelectionMode uint8

const (
	// SelectionChar selects a character stream from Anchor to Focus.
	SelectionChar SelectionMode = iota
	// SelectionWord selects whole words from Anchor to Focus.
	SelectionWord
	// SelectionLine selects entire logical lines from Anchor to Focus.
	SelectionLine
	// SelectionBlock selects a rectangular column region across rows.
	SelectionBlock
)

// Selection tracks an active or inactive terminal text selection in unified
// buffer coordinates (Pos.Row < 0 for scrollback, >= 0 for live screen).
type Selection struct {
	Active bool
	Mode   SelectionMode
	Anchor Pos
	Focus  Pos
}

// Start begins a new selection at pos with mode.
func (s *Selection) Start(pos Pos, mode SelectionMode) {
	s.Active = true
	s.Mode = mode
	s.Anchor = pos
	s.Focus = pos
}

// Update extends the active selection to pos.
func (s *Selection) Update(pos Pos) {
	if !s.Active {
		return
	}
	s.Focus = pos
}

// Clear deactivates and resets the selection.
func (s *Selection) Clear() {
	*s = Selection{}
}

// IsEmpty reports whether the selection is inactive.
func (s Selection) IsEmpty() bool { return !s.Active }

// Normalized returns (start, end) ordered in reading order (start <= end).
// For SelectionBlock, start is the top-left corner and end is the bottom-right
// corner of the rectangle.
func (s Selection) Normalized() (start, end Pos) {
	if s.Mode == SelectionBlock {
		minRow, maxRow := min(s.Anchor.Row, s.Focus.Row), max(s.Anchor.Row, s.Focus.Row)
		minCol, maxCol := min(s.Anchor.Col, s.Focus.Col), max(s.Anchor.Col, s.Focus.Col)
		return Pos{Col: minCol, Row: minRow}, Pos{Col: maxCol, Row: maxRow}
	}
	if s.Anchor.Compare(s.Focus) <= 0 {
		return s.Anchor, s.Focus
	}
	return s.Focus, s.Anchor
}

// Contains reports whether cell pos falls inside the selection.
func (s Selection) Contains(pos Pos) bool {
	if !s.Active {
		return false
	}
	start, end := s.Normalized()
	if pos.Row < start.Row || pos.Row > end.Row {
		return false
	}
	switch s.Mode {
	case SelectionBlock:
		return pos.Col >= start.Col && pos.Col <= end.Col
	case SelectionLine:
		return true
	default:
		if start.Row == end.Row {
			return pos.Col >= start.Col && pos.Col <= end.Col
		}
		if pos.Row == start.Row {
			return pos.Col >= start.Col
		}
		if pos.Row == end.Row {
			return pos.Col <= end.Col
		}
		return true
	}
}

// ExtractOptions customizes text extraction from terminal cells.
type ExtractOptions struct {
	// VisibleOnly omits cells with AttrHidden / AttrConceal set.
	VisibleOnly bool
}

// wordDelimiterClass classifies a cell's text for double-click word selection:
// 0 = whitespace, 1 = word/identifier/path token, 2 = punctuation delimiter.
func wordDelimiterClass(content string) int {
	if content == "" || content == " " {
		return 0
	}
	var first rune
	for _, r := range content {
		first = r
		break
	}
	if unicode.IsSpace(first) {
		return 0
	}
	if unicode.IsLetter(first) || unicode.IsDigit(first) || strings.ContainsRune("_-.~/@:+", first) {
		return 1
	}
	return 2
}
