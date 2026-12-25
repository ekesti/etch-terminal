package vt

import (
	"context"
	"io"
)

// DefaultCols, DefaultRows, and DefaultScrollbackLines are used when Options
// omits dimensions or scrollback capacity.
const (
	DefaultCols            = 80
	DefaultRows            = 24
	DefaultScrollbackLines = 10000
)

// Options configures a new virtual terminal instance.
type Options struct {
	// Cols and Rows specify the initial grid size (defaults to 80x24).
	Cols int
	Rows int
	// ScrollbackLines is the maximum number of lines retained in the main
	// screen's scrollback ring (0 uses DefaultScrollbackLines; < 0 disables).
	ScrollbackLines int
	// CellPixelWidth and CellPixelHeight report cell metrics to programs that
	// query pixel dimensions or enable SGR-pixel mouse / in-band resize.
	CellPixelWidth  int
	CellPixelHeight int
	// DefaultFg, DefaultBg, and DefaultCursor set the initial colors reported
	// to OSC 10/11/12 queries when programs ask for terminal colors.
	DefaultFg     Color
	DefaultBg     Color
	DefaultCursor Color
	// ClipboardReadPolicy controls OSC 52 clipboard read queries (default: ClipboardDeny).
	ClipboardReadPolicy ClipboardPolicy
	// NoClipboardWrite disables OSC 52 clipboard write requests when true.
	NoClipboardWrite bool
	// LinkProvider optionally detects custom clickable links in terminal rows.
	LinkProvider LinkProvider
	// Callbacks receives OSC/bell/mode/prompt notifications.
	Callbacks Callbacks
}

// Engine is the decoupled virtual terminal contract consumed by pty.Session
// and view.Terminal. Alternate VT backends (such as libghostty-vt) can
// implement this interface without modifying callers.
type Engine interface {
	io.ReadWriteCloser
	ReadContext(ctx context.Context, p []byte) (int, error)

	// Geometry & lifecycle
	Resize(cols, rows int)
	SetCellPixelSize(width, height int)
	Size() (cols, rows int)
	Reset()
	ClearScreen()

	// Thread-safe snapshots & dirty tracking
	Generation() uint64
	Snapshot() *Snapshot
	SnapshotInto(dst *Snapshot)

	// Scrollback & viewport offset
	ScrollOffset() int
	SetScrollOffset(lines int)
	ScrollBy(delta int)
	ScrollToBottom()
	ScrollbackLen() int
	SetScrollbackSize(maxLines int)
	ClearScrollback()

	// Metadata & state queries
	IsAltScreen() bool
	Modes() Modes
	Title() string
	IconName() string
	CWD() string
	Dir() string
	Cursor() CursorState
	ShellStatus() (status ShellStatus, lastExitCode int, hasExitCode bool)
	PromptMarks(mark PromptMark) []int
	CommandStartPos() (Pos, bool)
	PrevPromptRow(fromBufRow int) (int, bool)
	NextPromptRow(fromBufRow int) (int, bool)

	// Text extraction, selection & search
	Text(start, end Pos) string
	TextWithOptions(start, end Pos, opts ExtractOptions) string
	BlockText(start, end Pos) string
	BlockTextWithOptions(start, end Pos, opts ExtractOptions) string
	SelectedText(sel Selection) string
	SelectedTextWithOptions(sel Selection, opts ExtractOptions) string
	SelectAll() Selection
	WordBoundsAt(pos Pos) (start, end Pos, ok bool)
	LineBoundsAt(bufRow int) (start, end Pos, ok bool)
	Search(query string, opts SearchOptions) []Match
	SearchWithError(query string, opts SearchOptions) ([]Match, error)

	// Hyperlinks & URL/file-path auto-detection
	HyperlinkAt(pos Pos) (Hyperlink, bool)
	LinkAt(pos Pos) (LinkSpan, bool)
	URLSpanAt(pos Pos) (URLSpan, bool)
	DetectLinksInRow(bufRow int) []LinkSpan
	DetectURLsInRow(bufRow int) []URLSpan

	// Input encoding & sending
	EncodeKey(ev KeyEvent) []byte
	EncodeMouse(ev MouseEvent) []byte
	EncodePaste(text string) []byte
	EncodeFocus(focused bool) []byte
	SendKey(ev KeyEvent)
	SendMouse(ev MouseEvent)
	SendText(text string)
	Paste(text string)
	Focus()
	Blur()

	// Configuration
	SetCallbacks(cb Callbacks)
	SetClipboardPolicy(readPolicy ClipboardPolicy, noWrite bool)
	SetLinkProvider(provider LinkProvider)
	SetDefaultColors(fg, bg, cursor Color)
}
