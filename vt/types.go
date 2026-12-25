// Package vt provides a backend-agnostic virtual terminal emulator abstraction,
// thread-safe screen snapshots with per-row dirty/generation tracking,
// scrollback management, selection, search, OSC event handling, URL detection,
// and xterm/Kitty/SGR input encoding.
//
// The default backend is powered by charm.land/cvt, hidden behind the Engine
// interface so alternate backends (such as libghostty-vt) can be swapped in
// without changing higher-level packages.
package vt

import (
	"net/url"
	"strings"
)

// ColorKind identifies how a Color value should be interpreted.
type ColorKind uint8

const (
	// ColorDefault means use the theme/terminal default foreground or background.
	ColorDefault ColorKind = iota
	// ColorIndexed is an ANSI palette color (0..15 basic, 16..231 cube, 232..255 gray).
	ColorIndexed
	// ColorRGB is a 24-bit truecolor value.
	ColorRGB
)

// Color is a compact, allocation-free terminal color value.
type Color struct {
	Kind  ColorKind
	Index uint8
	R     uint8
	G     uint8
	B     uint8
}

// DefaultColor returns the zero Color representing the terminal default.
func DefaultColor() Color { return Color{} }

// IndexedColor returns an indexed 256-color value.
func IndexedColor(index uint8) Color {
	return Color{Kind: ColorIndexed, Index: index}
}

// RGBColor returns a 24-bit truecolor value.
func RGBColor(r, g, b uint8) Color {
	return Color{Kind: ColorRGB, R: r, G: g, B: b}
}

// IsDefault reports whether c is the terminal default color.
func (c Color) IsDefault() bool { return c.Kind == ColorDefault }

// ANSI256RGB returns the standard xterm RGB components for any 8-bit palette
// index (0..255). Callers that support custom themes should resolve indices
// 0..15 through their theme palette first (unless overridden via OSC 4).
func ANSI256RGB(index uint8) (r, g, b uint8) {
	if index < 16 {
		rgb := ansi16Defaults[index]
		return rgb[0], rgb[1], rgb[2]
	}
	if index < 232 {
		n := index - 16
		ri := n / 36
		gi := (n % 36) / 6
		bi := n % 6
		levels := [6]uint8{0, 95, 135, 175, 215, 255}
		return levels[ri], levels[gi], levels[bi]
	}
	v := uint8(8 + int(index-232)*10)
	return v, v, v
}

var ansi16Defaults = [16][3]uint8{
	{0x00, 0x00, 0x00}, // 0: black
	{0xcd, 0x31, 0x31}, // 1: red
	{0x0d, 0xbc, 0x79}, // 2: green
	{0xe5, 0xe5, 0x10}, // 3: yellow
	{0x24, 0x72, 0xc8}, // 4: blue
	{0xbc, 0x3f, 0xbc}, // 5: magenta
	{0x11, 0xa8, 0xcd}, // 6: cyan
	{0xe5, 0xe5, 0xe5}, // 7: white
	{0x66, 0x66, 0x66}, // 8: bright black
	{0xf1, 0x4c, 0x4c}, // 9: bright red
	{0x23, 0xd1, 0x8b}, // 10: bright green
	{0xf5, 0xf5, 0x43}, // 11: bright yellow
	{0x3b, 0x8e, 0xea}, // 12: bright blue
	{0xd6, 0x70, 0xd6}, // 13: bright magenta
	{0x29, 0xb8, 0xdb}, // 14: bright cyan
	{0xff, 0xff, 0xff}, // 15: bright white
}

// Attr is a bitmask of SGR text attributes.
type Attr uint8

const (
	AttrBold Attr = 1 << iota
	AttrFaint
	AttrItalic
	AttrBlink
	AttrRapidBlink
	AttrInverse
	AttrHidden
	AttrStrikethrough
)

// AttrDim is an alias for AttrFaint.
const AttrDim = AttrFaint

// AttrReverse is an alias for AttrInverse.
const AttrReverse = AttrInverse

// AttrConceal is an alias for AttrHidden.
const AttrConceal = AttrHidden

// UnderlineStyle specifies how a cell's underline is drawn.
type UnderlineStyle uint8

const (
	UnderlineNone UnderlineStyle = iota
	UnderlineSingle
	UnderlineDouble
	UnderlineCurly
	UnderlineDotted
	UnderlineDashed
)

// Style holds the visual presentation attributes of a terminal cell.
// It is a pure comparable value type so style runs can be coalesced with `==`.
type Style struct {
	Fg             Color
	Bg             Color
	UnderlineColor Color
	Underline      UnderlineStyle
	Attrs          Attr
}

// Has reports whether all bits in a are set on s.
func (s Style) Has(a Attr) bool { return s.Attrs&a == a }

// Hyperlink represents an OSC 8 explicit hyperlink attached to a cell.
type Hyperlink struct {
	URL    string
	Params string
}

// IsEmpty reports whether the hyperlink has no URL.
func (h Hyperlink) IsEmpty() bool { return h.URL == "" }

// ID extracts the optional `id=...` parameter from Params, if present.
func (h Hyperlink) ID() string {
	if h.Params == "" {
		return ""
	}
	for part := range strings.SplitSeq(h.Params, ":") {
		if id, ok := strings.CutPrefix(part, "id="); ok {
			return id
		}
	}
	return ""
}

// Cell is a single grid cell in a terminal snapshot.
type Cell struct {
	// Content is the grapheme cluster text (empty or " " for blank cells).
	Content string
	// Style is the visual style of the cell.
	Style Style
	// Link is the optional OSC 8 hyperlink attached to the cell.
	Link Hyperlink
	// Width is the display column width (1 for narrow, 2 for wide CJK/emoji,
	// 0 for the trailing continuation cell of a wide character).
	Width uint8
	// Continuation is true for trailing placeholder cells of a wide character.
	Continuation bool
}

// IsBlank reports whether the cell has no visible glyph and default styling.
func (c Cell) IsBlank() bool {
	if c.Continuation {
		return false
	}
	if c.Content != "" && c.Content != " " {
		return false
	}
	return c.Style == (Style{}) && c.Link.IsEmpty()
}

// CursorStyle identifies the visual shape of the terminal cursor.
type CursorStyle uint8

const (
	CursorBlock CursorStyle = iota
	CursorUnderline
	CursorBar
)

// CursorState describes the terminal cursor position and appearance.
type CursorState struct {
	Col     int
	Row     int
	Style   CursorStyle
	Visible bool
	Blink   bool
	Color   Color
}

// Pos identifies a cell in unified scrollback+screen coordinates.
// Row in [0, Rows) refers to a live screen row; Row < 0 refers to a line in
// the main screen's scrollback (-1 is newest, -ScrollbackLen is oldest).
type Pos struct {
	Col int
	Row int
}

// Compare returns -1 if p is before o, 0 if equal, or +1 if p is after o
// in reading order (row-major).
func (p Pos) Compare(o Pos) int {
	if p.Row < o.Row {
		return -1
	}
	if p.Row > o.Row {
		return 1
	}
	if p.Col < o.Col {
		return -1
	}
	if p.Col > o.Col {
		return 1
	}
	return 0
}

// ViewportToBufferRow converts a 0-based viewport row to a unified buffer row
// given the current ScrollOffset (lines scrolled back into scrollback).
func ViewportToBufferRow(viewRow, scrollOffset int) int {
	return viewRow - scrollOffset
}

// BufferToViewportRow converts a unified buffer row to a 0-based viewport row
// given ScrollOffset and visible viewport height (rows).
func BufferToViewportRow(bufRow, scrollOffset, rows int) (int, bool) {
	v := bufRow + scrollOffset
	return v, v >= 0 && v < rows
}

// Modes captures active terminal input/display modes relevant to a UI host.
type Modes struct {
	BracketedPaste     bool
	FocusEvents        bool
	AppCursorKeys      bool
	AppKeypad          bool
	MouseX10           bool
	MouseNormal        bool
	MouseButton        bool
	MouseAny           bool
	MouseSGR           bool
	MouseSGRPixel      bool
	AlternateScroll    bool
	SynchronizedOutput bool
	AutoWrap           bool
	Origin             bool
	Insert             bool
	LineFeedNewLine    bool
	LightDark          bool
}

// MouseTracking reports whether the running application has enabled any mouse
// reporting mode.
func (m Modes) MouseTracking() bool {
	return m.MouseX10 || m.MouseNormal || m.MouseButton || m.MouseAny
}

// WantsMouseMotion reports whether mouse movement should be forwarded to the
// application given whether a mouse button is currently held.
func (m Modes) WantsMouseMotion(buttonHeld bool) bool {
	return m.MouseAny || (m.MouseButton && buttonHeld)
}

// PromptMark identifies an OSC 133 shell integration semantic prompt mark.
type PromptMark byte

const (
	PromptStart  PromptMark = 'A' // Start of prompt
	CommandStart PromptMark = 'B' // End of prompt / start of command input
	OutputStart  PromptMark = 'C' // Start of command output
	CommandEnd   PromptMark = 'D' // Command finished (may include exit code)
)

// ShellStatus represents the shell execution state tracked via OSC 133 marks.
type ShellStatus uint8

const (
	// ShellUnknown means no OSC 133 semantic prompt marks have been received yet.
	ShellUnknown ShellStatus = iota
	// ShellIdle means the shell is at a prompt waiting for user input.
	ShellIdle
	// ShellRunning means a command is currently executing (between C and D marks).
	ShellRunning
)

// ClipboardPolicy controls how OSC 52 clipboard read queries are handled.
type ClipboardPolicy uint8

const (
	// ClipboardDeny rejects all OSC 52 clipboard read requests (secure default).
	ClipboardDeny ClipboardPolicy = iota
	// ClipboardAllow permits OSC 52 read requests via Callbacks.OnClipboardRead.
	ClipboardAllow
	// ClipboardAsk delegates approval to Callbacks.OnClipboardRead.
	ClipboardAsk
)

// ProgressState identifies an OSC 9;4 terminal progress bar state.
type ProgressState int

const (
	ProgressHidden ProgressState = iota
	ProgressNormal
	ProgressError
	ProgressIndeterminate
	ProgressWarning
)

// Progress holds the latest OSC 9;4 progress report.
type Progress struct {
	State   ProgressState
	Percent int // 0..100, or -1 if omitted
}

// Snapshot is an immutable point-in-time copy of the visible terminal grid and
// metadata, safe to read on the UI thread without locking the emulator.
type Snapshot struct {
	// Gen is the monotonic terminal state generation.
	Gen uint64
	// Cols and Rows are the dimensions of the visible grid.
	Cols int
	Rows int
	// Cells holds Rows*Cols cells in row-major order.
	Cells []Cell
	// RowGens holds the per-visible-row generation counter (len == Rows).
	// Unchanged rows keep the same generation across frames so renderers can
	// cache per-row shaped runs / draw commands.
	RowGens []uint64
	// Cursor is the live cursor state (Row is live-screen relative).
	Cursor CursorState
	// AltScreen reports whether the alternate screen buffer is active.
	AltScreen bool
	// ScrollbackLen is the total number of lines currently in scrollback.
	ScrollbackLen int
	// ScrollOffset is how many lines the viewport is scrolled back (0 = live).
	ScrollOffset int
	// Title, IconName, and CWD are the latest OSC title/cwd metadata.
	Title    string
	IconName string
	CWD      string
	// Modes holds the active terminal modes.
	Modes Modes
	// DefaultFg, DefaultBg, and DefaultCursor hold OSC 10/11/12 overrides when
	// non-default (ColorDefault means use the host theme).
	DefaultFg     Color
	DefaultBg     Color
	DefaultCursor Color
	// PaletteOverrides maps palette indices modified via OSC 4 to their RGB color.
	// It is nil when no OSC 4 overrides are active.
	PaletteOverrides map[uint8]Color
	// Progress holds the latest OSC 9;4 progress state.
	Progress Progress
	// ShellStatus and LastExitCode reflect the latest OSC 133 shell state.
	ShellStatus  ShellStatus
	LastExitCode int
	HasExitCode  bool
}

// Row returns the slice of Cols cells for visible viewport row y, or nil if
// y is out of bounds.
func (s *Snapshot) Row(y int) []Cell {
	if s == nil || y < 0 || y >= s.Rows || s.Cols <= 0 {
		return nil
	}
	start := y * s.Cols
	return s.Cells[start : start+s.Cols]
}

// CellAt returns the cell at visible viewport coordinates (col, row), or a
// zero Cell if out of bounds.
func (s *Snapshot) CellAt(col, row int) Cell {
	if s == nil || row < 0 || row >= s.Rows || col < 0 || col >= s.Cols {
		return Cell{}
	}
	return s.Cells[row*s.Cols+col]
}

// VisibleCursor returns the cursor's viewport row and whether it is visible in
// the current scrolled viewport.
func (s *Snapshot) VisibleCursor() (col, viewRow int, visible bool) {
	if s == nil || !s.Cursor.Visible {
		return 0, 0, false
	}
	v, ok := BufferToViewportRow(s.Cursor.Row, s.ScrollOffset, s.Rows)
	return s.Cursor.Col, v, ok
}

// Callbacks receives asynchronous notifications emitted by VT sequences.
// Void callbacks are dispatched after the Terminal lock is released so
// handlers may safely query Terminal methods without deadlocking.
// OnClipboardRead is called synchronously during Write because the terminal
// must reply immediately on the input stream; it must not lock the Terminal.
type Callbacks struct {
	OnBell             func()
	OnTitle            func(title string)
	OnIconName         func(name string)
	OnCWD              func(cwd string)
	OnAltScreen        func(alt bool)
	OnClipboardWrite   func(selection byte, data []byte)
	OnClipboardRead    func(selection byte) ([]byte, bool)
	OnNotify           func(title, body string)
	OnProgress         func(p Progress)
	OnPromptMark       func(mark PromptMark, exitCode int)
	OnShellStatus      func(status ShellStatus, lastExitCode int)
	OnCursorStyle      func(style CursorStyle, blink bool)
	OnCursorVisibility func(visible bool)
	OnColorChange      func()
}

// ParseOSC7 extracts a filesystem path from an OSC 7 working directory value
// (e.g. "file://hostname/Users/name/my%20dir" -> "/Users/name/my dir").
// If raw is already a plain path or cannot be parsed as a file URI, raw is
// returned unchanged.
func ParseOSC7(raw string) string {
	if raw == "" {
		return ""
	}
	if !strings.HasPrefix(raw, "file://") {
		return raw
	}
	u, err := url.Parse(raw)
	if err != nil || u.Path == "" {
		return raw
	}
	// On Windows, file:///C:/Users/... parses with leading slash "/C:/Users/...".
	if len(u.Path) >= 3 && u.Path[0] == '/' && ((u.Path[1] >= 'A' && u.Path[1] <= 'Z') || (u.Path[1] >= 'a' && u.Path[1] <= 'z')) && u.Path[2] == ':' {
		return u.Path[1:]
	}
	return u.Path
}
