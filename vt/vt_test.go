package vt_test

import (
	"bytes"
	"encoding/base64"
	"fmt"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"ekesti.dev/etch-terminal/vt"
)

func TestBasicTextSGRAndWideChars(t *testing.T) {
	t.Parallel()

	term := vt.New(vt.Options{Cols: 40, Rows: 10})
	defer term.Close()

	// Bold + italic + red fg + 256 bg + curly underline + truecolor underline color + wide CJK.
	seq := "\x1b[1;3;31;48;5;200;4:3;58;2;10;20;30mHi\x1b[0m \x1b[38;2;12;34;56;9;2;7;8mX\x1b[0m世界"
	if _, err := term.Write([]byte(seq)); err != nil {
		t.Fatalf("Write: %v", err)
	}

	snap := term.Snapshot()
	if snap.Cols != 40 || snap.Rows != 10 {
		t.Fatalf("size = %dx%d, want 40x10", snap.Cols, snap.Rows)
	}

	c0 := snap.CellAt(0, 0)
	if c0.Content != "H" || c0.Width != 1 {
		t.Fatalf("cell(0,0) = %+v, want 'H' w=1", c0)
	}
	if !c0.Style.Has(vt.AttrBold | vt.AttrItalic) {
		t.Errorf("expected bold+italic attrs, got %08b", c0.Style.Attrs)
	}
	if c0.Style.Fg != vt.IndexedColor(1) {
		t.Errorf("fg = %+v, want indexed 1", c0.Style.Fg)
	}
	if c0.Style.Bg != vt.IndexedColor(200) {
		t.Errorf("bg = %+v, want indexed 200", c0.Style.Bg)
	}
	if c0.Style.Underline != vt.UnderlineCurly {
		t.Errorf("underline = %v, want UnderlineCurly", c0.Style.Underline)
	}
	if c0.Style.UnderlineColor != vt.RGBColor(10, 20, 30) {
		t.Errorf("underline color = %+v, want RGB(10,20,30)", c0.Style.UnderlineColor)
	}

	// Cell 3 is 'X' with truecolor fg, strikethrough, faint, inverse, hidden.
	c3 := snap.CellAt(3, 0)
	if c3.Content != "X" {
		t.Fatalf("cell(3,0) = %q, want X", c3.Content)
	}
	if c3.Style.Fg != vt.RGBColor(12, 34, 56) {
		t.Errorf("truecolor fg = %+v, want RGB(12,34,56)", c3.Style.Fg)
	}
	if !c3.Style.Has(vt.AttrStrikethrough | vt.AttrFaint | vt.AttrInverse | vt.AttrHidden) {
		t.Errorf("attrs = %08b, missing expected flags", c3.Style.Attrs)
	}

	// Cells 4..7 are wide chars '世' (cols 4-5) and '界' (cols 6-7).
	c4 := snap.CellAt(4, 0)
	c5 := snap.CellAt(5, 0)
	if c4.Content != "世" || c4.Width != 2 || c4.Continuation {
		t.Errorf("cell(4,0) = %+v, want wide '世'", c4)
	}
	if !c5.Continuation || c5.Width != 0 {
		t.Errorf("cell(5,0) = %+v, want continuation cell", c5)
	}
}

func TestUnderlineVariants(t *testing.T) {
	t.Parallel()

	term := vt.New(vt.Options{Cols: 20, Rows: 4})
	defer term.Close()

	_, _ = term.Write([]byte("\x1b[4ma\x1b[21mb\x1b[4:3mc\x1b[4:4md\x1b[4:5me\x1b[4:0mf"))
	snap := term.Snapshot()

	want := []vt.UnderlineStyle{
		vt.UnderlineSingle,
		vt.UnderlineDouble,
		vt.UnderlineCurly,
		vt.UnderlineDotted,
		vt.UnderlineDashed,
		vt.UnderlineNone,
	}
	for i, w := range want {
		if got := snap.CellAt(i, 0).Style.Underline; got != w {
			t.Errorf("col %d underline = %v, want %v", i, got, w)
		}
	}
}

func TestDirtyRowAndSnapshotInto(t *testing.T) {
	t.Parallel()

	term := vt.New(vt.Options{Cols: 20, Rows: 5})
	defer term.Close()

	_, _ = term.Write([]byte("line0\r\nline1\r\nline2"))
	var snap vt.Snapshot
	term.SnapshotInto(&snap)
	gen1 := snap.Gen
	row0Gen := snap.RowGens[0]
	row1Gen := snap.RowGens[1]
	row2Gen := snap.RowGens[2]

	// Steady snapshot: nothing changed, Gen stays equal.
	term.SnapshotInto(&snap)
	if snap.Gen != gen1 {
		t.Fatalf("steady gen changed: %d != %d", snap.Gen, gen1)
	}

	// Update only row 2.
	_, _ = term.Write([]byte("X"))
	term.SnapshotInto(&snap)
	if snap.Gen <= gen1 {
		t.Fatalf("gen did not advance: %d <= %d", snap.Gen, gen1)
	}
	if snap.RowGens[0] != row0Gen || snap.RowGens[1] != row1Gen {
		t.Errorf("untouched rows bumped: row0 %d->%d, row1 %d->%d", row0Gen, snap.RowGens[0], row1Gen, snap.RowGens[1])
	}
	if snap.RowGens[2] <= row2Gen {
		t.Errorf("dirty row 2 did not advance: %d <= %d", snap.RowGens[2], row2Gen)
	}
	if snap.CellAt(5, 2).Content != "X" {
		t.Errorf("cell(5,2) = %q, want X", snap.CellAt(5, 2).Content)
	}

	// Move cursor only without modifying cells: Gen advances, RowGens unchanged.
	gen2 := snap.Gen
	row2Gen2 := snap.RowGens[2]
	_, _ = term.Write([]byte("\x1b[1;1H"))
	term.SnapshotInto(&snap)
	if snap.Gen <= gen2 {
		t.Errorf("cursor move did not bump Gen")
	}
	if snap.RowGens[2] != row2Gen2 {
		t.Errorf("cursor-only move dirtied row 2")
	}
	if snap.Cursor.Col != 0 || snap.Cursor.Row != 0 {
		t.Errorf("cursor = (%d,%d), want (0,0)", snap.Cursor.Col, snap.Cursor.Row)
	}
}

func TestSnapshotIntoScrolledInPlaceAndFullRing(t *testing.T) {
	t.Parallel()

	// Case 1: Scrolled back by 1 row, in-place write edits live row 0 (visible at viewport row 1).
	term := vt.New(vt.Options{Cols: 12, Rows: 4, ScrollbackLines: 10})
	defer term.Close()

	_, _ = term.Write([]byte("sb0\r\nOLD\r\nl1\r\nl2\r\nl3"))
	term.SetScrollOffset(1)

	var snap vt.Snapshot
	term.SnapshotInto(&snap)
	if got := rowString(&snap, 0); got != "sb0" {
		t.Fatalf("scrolled viewport row 0 = %q, want sb0", got)
	}
	if got := rowString(&snap, 1); got != "OLD" {
		t.Fatalf("scrolled viewport row 1 = %q, want OLD", got)
	}

	// In-place overwrite on live screen row 0 without scrolling.
	_, _ = term.Write([]byte("\x1b[1;1HNEW"))
	term.SnapshotInto(&snap)
	if got := rowString(&snap, 1); got != "NEW" {
		t.Errorf("scrolled viewport row 1 after in-place live edit = %q, want NEW", got)
	}

	// Case 2: Full scrollback ring (maxLines=3), ScrollOffset==3, ring rotates keeping len==offset==3.
	ring := vt.New(vt.Options{Cols: 12, Rows: 3, ScrollbackLines: 3})
	defer ring.Close()

	for i := 1; i <= 6; i++ {
		_, _ = fmt.Fprintf(ring, "L%d\r\n", i)
	}
	ring.SetScrollOffset(3)
	var ringSnap vt.Snapshot
	ring.SnapshotInto(&ringSnap)
	beforeTop := rowString(&ringSnap, 0)
	if beforeTop != "L2" {
		t.Fatalf("full ring top = %q, want L2", beforeTop)
	}

	// Push 2 more lines so scrollback rotates while ScrollbackLen==3 and ScrollOffset==3 stay constant.
	_, _ = ring.Write([]byte("L7\r\nL8\r\n"))
	ring.SnapshotInto(&ringSnap)
	if got := rowString(&ringSnap, 0); got != "L4" {
		t.Errorf("full ring top after rotation = %q, want L4 (stale snapshot)", got)
	}
}

func rowString(s *vt.Snapshot, y int) string {
	row := s.Row(y)
	var sb strings.Builder
	for _, c := range row {
		if c.Continuation {
			continue
		}
		if c.Content == "" {
			sb.WriteByte(' ')
		} else {
			sb.WriteString(c.Content)
		}
	}
	return strings.TrimRight(sb.String(), " ")
}

func TestConcurrentWriteResetClearAndClose(t *testing.T) {
	t.Parallel()

	for range 20 {
		term := vt.New(vt.Options{Cols: 20, Rows: 6})
		var wg sync.WaitGroup
		wg.Add(4)
		go func() {
			defer wg.Done()
			for range 50 {
				_, _ = term.Write([]byte("hello\r\n"))
			}
		}()
		go func() {
			defer wg.Done()
			for range 20 {
				term.Reset()
			}
		}()
		go func() {
			defer wg.Done()
			for range 20 {
				term.ClearScreen()
				term.Resize(24, 8)
			}
		}()
		go func() {
			defer wg.Done()
			time.Sleep(time.Millisecond)
			_ = term.Close()
		}()
		wg.Wait()
		_ = term.Close()
	}
}

func TestCursorStyleVisibilityAndAltScreen(t *testing.T) {
	t.Parallel()

	var altEvents []bool
	var visEvents []bool
	term := vt.New(vt.Options{
		Cols: 20,
		Rows: 5,
		Callbacks: vt.Callbacks{
			OnAltScreen:        func(alt bool) { altEvents = append(altEvents, alt) },
			OnCursorVisibility: func(vis bool) { visEvents = append(visEvents, vis) },
		},
	})
	defer term.Close()

	_, _ = term.Write([]byte("main\x1b[5 q\x1b[?25l")) // blinking bar, hidden
	cur := term.Cursor()
	if cur.Style != vt.CursorBar || !cur.Blink || cur.Visible {
		t.Fatalf("cursor = %+v, want bar/blink/hidden", cur)
	}

	_, _ = term.Write([]byte("\x1b[4 q\x1b[?25h")) // steady underline, visible
	cur = term.Cursor()
	if cur.Style != vt.CursorUnderline || cur.Blink || !cur.Visible {
		t.Fatalf("cursor = %+v, want underline/steady/visible", cur)
	}

	// Enter alt screen.
	_, _ = term.Write([]byte("\x1b[?1049halt-content"))
	if !term.IsAltScreen() {
		t.Fatalf("expected alt screen active")
	}
	if got := term.Text(vt.Pos{Col: 0, Row: 0}, vt.Pos{Col: 19, Row: 0}); got != "alt-content" {
		t.Errorf("alt screen row 0 = %q, want alt-content", got)
	}

	// Leave alt screen; main screen content is restored.
	_, _ = term.Write([]byte("\x1b[?1049l"))
	if term.IsAltScreen() {
		t.Fatalf("expected main screen active")
	}
	if got := term.Text(vt.Pos{Col: 0, Row: 0}, vt.Pos{Col: 19, Row: 0}); got != "main" {
		t.Errorf("main screen row 0 = %q, want main", got)
	}
	if len(altEvents) != 2 || !altEvents[0] || altEvents[1] {
		t.Errorf("altEvents = %v, want [true false]", altEvents)
	}
	if len(visEvents) < 2 {
		t.Errorf("expected visibility events, got %v", visEvents)
	}
}

func TestScrollbackClearScreenAndReflow(t *testing.T) {
	t.Parallel()

	term := vt.New(vt.Options{Cols: 10, Rows: 3, ScrollbackLines: 50})
	defer term.Close()

	for i := 1; i <= 8; i++ {
		_, _ = fmt.Fprintf(term, "line-%d\r\n", i)
	}
	if sb := term.ScrollbackLen(); sb == 0 {
		t.Fatalf("expected non-empty scrollback")
	}

	// Scroll up into history.
	term.ScrollBy(3)
	if term.ScrollOffset() != 3 {
		t.Fatalf("ScrollOffset = %d, want 3", term.ScrollOffset())
	}
	snap := term.Snapshot()
	if _, _, vis := snap.VisibleCursor(); vis {
		t.Errorf("cursor should be off-screen when scrolled up 3 rows on 3-row terminal")
	}
	term.ScrollToBottom()
	if term.ScrollOffset() != 0 {
		t.Fatalf("ScrollOffset = %d, want 0", term.ScrollOffset())
	}

	// Write wide chars on current cursor row, then ClearScreen().
	_, _ = term.Write([]byte("提示>世界"))
	term.ClearScreen()
	if term.ScrollbackLen() != 0 {
		t.Errorf("ClearScreen should clear scrollback, got %d", term.ScrollbackLen())
	}
	if got := term.Text(vt.Pos{Col: 0, Row: 0}, vt.Pos{Col: 9, Row: 0}); got != "提示>世界" {
		t.Errorf("row 0 after ClearScreen = %q, want %q", got, "提示>世界")
	}
	if cur := term.Cursor(); cur.Row != 0 {
		t.Errorf("cursor row after ClearScreen = %d, want 0", cur.Row)
	}

	// Reflow on resize: narrow to 5 cols then widen back to 20.
	term.Reset()
	_, _ = term.Write([]byte("abcdefghij"))
	term.Resize(5, 4)
	term.Resize(20, 4)
	if got := term.Text(vt.Pos{Col: 0, Row: 0}, vt.Pos{Col: 19, Row: 0}); got != "abcdefghij" {
		t.Errorf("after reflow = %q, want abcdefghij", got)
	}
}

func TestSelectionModesAndVisibleOnly(t *testing.T) {
	t.Parallel()

	term := vt.New(vt.Options{Cols: 20, Rows: 4})
	defer term.Close()

	_, _ = term.Write([]byte("hello_world foo\r\n12345 67890\r\nvis\x1b[8mSECRET\x1b[0mend"))

	// Word bounds at "hello_world".
	ws, we, ok := term.WordBoundsAt(vt.Pos{Col: 3, Row: 0})
	if !ok || ws != (vt.Pos{Col: 0, Row: 0}) || we != (vt.Pos{Col: 10, Row: 0}) {
		t.Fatalf("WordBoundsAt(3,0) = (%v,%v,%v), want (0,0)-(10,0)", ws, we, ok)
	}

	// Char selection.
	var sel vt.Selection
	sel.Start(vt.Pos{Col: 6, Row: 0}, vt.SelectionChar)
	sel.Update(vt.Pos{Col: 4, Row: 1})
	if got := term.SelectedText(sel); got != "world foo\n12345" {
		t.Errorf("char selection = %q, want %q", got, "world foo\n12345")
	}

	// Block selection (cols 0..4 on rows 0..1).
	sel.Start(vt.Pos{Col: 4, Row: 1}, vt.SelectionBlock)
	sel.Update(vt.Pos{Col: 0, Row: 0})
	if !sel.Contains(vt.Pos{Col: 2, Row: 0}) || sel.Contains(vt.Pos{Col: 6, Row: 0}) {
		t.Errorf("block Contains mismatch")
	}
	if got := term.SelectedText(sel); got != "hello\n12345" {
		t.Errorf("block selection = %q, want %q", got, "hello\n12345")
	}

	// Line selection + CopyVisibleOnly omitting AttrHidden.
	ls, le, ok := term.LineBoundsAt(2)
	if !ok {
		t.Fatalf("LineBoundsAt(2) failed")
	}
	sel.Start(ls, vt.SelectionLine)
	sel.Update(le)
	if got := term.SelectedText(sel); got != "visSECRETend" {
		t.Errorf("normal line = %q, want visSECRETend", got)
	}
	if got := term.SelectedTextWithOptions(sel, vt.ExtractOptions{VisibleOnly: true}); got != "vis      end" {
		t.Errorf("visible-only line = %q, want %q", got, "vis      end")
	}

	// SelectAll covers scrollback + screen.
	all := term.SelectAll()
	if !all.Active || !strings.Contains(term.SelectedText(all), "hello_world") {
		t.Errorf("SelectAll failed: %+v", all)
	}
}

func TestSearchPlainRegexAndStatus(t *testing.T) {
	t.Parallel()

	term := vt.New(vt.Options{Cols: 30, Rows: 3, ScrollbackLines: 50})
	defer term.Close()

	_, _ = term.Write([]byte("Alpha beta\r\nalpha-2\r\ngamma\r\nALPHA 3\r\ndelta"))

	// Case-insensitive plain search across scrollback + screen.
	matches := term.Search("alpha", vt.SearchOptions{})
	if len(matches) != 3 {
		t.Fatalf("plain matches = %d (%+v), want 3", len(matches), matches)
	}
	if matches[0].Start.Row >= 0 {
		t.Errorf("expected first match in scrollback (row < 0), got %+v", matches[0])
	}

	// Case-sensitive search.
	cs := term.Search("ALPHA", vt.SearchOptions{CaseSensitive: true})
	if len(cs) != 1 || cs[0].Text != "ALPHA" {
		t.Errorf("case-sensitive matches = %+v, want 1 ALPHA", cs)
	}

	// Regex search.
	rx, err := term.SearchWithError(`alpha-\d+`, vt.SearchOptions{Regex: true})
	if err != nil || len(rx) != 1 || rx[0].Text != "alpha-2" {
		t.Errorf("regex matches = %+v (err=%v), want alpha-2", rx, err)
	}

	// Invalid regex returns error.
	if _, err := term.SearchWithError(`[unclosed`, vt.SearchOptions{Regex: true}); err == nil {
		t.Errorf("expected error for invalid regex")
	}

	// SearchStatus navigation.
	var st vt.SearchStatus
	st.SetMatches("alpha", vt.SearchOptions{}, matches)
	if st.Total() != 3 || st.Active != 2 {
		t.Fatalf("status = %+v, want total=3 active=2", st)
	}
	m, ok := st.Next()
	if !ok || st.Active != 0 || m != matches[0] {
		t.Errorf("Next wrapped = (%+v,%v) active=%d", m, ok, st.Active)
	}
	m, ok = st.Prev()
	if !ok || st.Active != 2 || m != matches[2] {
		t.Errorf("Prev wrapped = (%+v,%v) active=%d", m, ok, st.Active)
	}
}

func TestOSCCallbacksNonDeadlockingAndPolicies(t *testing.T) {
	t.Parallel()

	var (
		bellCount     atomic.Int32
		gotTitle      string
		gotCWD        string
		gotClipWrite  string
		gotNotify     string
		gotProgress   vt.Progress
		gotShellState vt.ShellStatus
		gotExitCode   int
	)

	var term *vt.Terminal
	term = vt.New(vt.Options{
		Cols:                40,
		Rows:                6,
		ClipboardReadPolicy: vt.ClipboardDeny,
		Callbacks: vt.Callbacks{
			OnBell: func() { bellCount.Add(1) },
			OnTitle: func(title string) {
				// Re-enter Terminal from callback to prove no deadlock!
				gotTitle = term.Title()
				_ = title
			},
			OnCWD: func(cwd string) { gotCWD = cwd },
			OnClipboardWrite: func(_ byte, data []byte) {
				gotClipWrite = string(data)
			},
			OnClipboardRead: func(_ byte) ([]byte, bool) {
				return []byte("secret-clip"), true
			},
			OnNotify: func(title, body string) {
				gotNotify = title + ":" + body
			},
			OnProgress: func(p vt.Progress) { gotProgress = p },
			OnShellStatus: func(st vt.ShellStatus, ec int) {
				gotShellState = st
				gotExitCode = ec
			},
		},
	})
	defer term.Close()

	// Bell + Title + OSC 7 CWD + OSC 52 write + OSC 9;4 progress + OSC 777 notify.
	clipB64 := base64.StdEncoding.EncodeToString([]byte("copied-text"))
	seq := "\x07" +
		"\x1b]2;Etch Terminal\x07" +
		"\x1b]7;file://localhost/Users/dev/my%20repo\x07" +
		"\x1b]52;c;" + clipB64 + "\x07" +
		"\x1b]9;4;1;75\x07" +
		"\x1b]777;notify;Build;Passed\x07"
	_, _ = term.Write([]byte(seq))

	if bellCount.Load() != 1 {
		t.Errorf("bellCount = %d, want 1", bellCount.Load())
	}
	if gotTitle != "Etch Terminal" {
		t.Errorf("title = %q, want Etch Terminal", gotTitle)
	}
	if gotCWD != "/Users/dev/my repo" || term.Dir() != "/Users/dev/my repo" {
		t.Errorf("cwd = %q / %q, want /Users/dev/my repo", gotCWD, term.Dir())
	}
	if gotClipWrite != "copied-text" {
		t.Errorf("clipWrite = %q, want copied-text", gotClipWrite)
	}
	if gotProgress.State != vt.ProgressNormal || gotProgress.Percent != 75 {
		t.Errorf("progress = %+v, want Normal/75", gotProgress)
	}
	if gotNotify != "Build:Passed" {
		t.Errorf("notify = %q, want Build:Passed", gotNotify)
	}

	// OSC 52 write blocked when NoClipboardWrite is true.
	term.SetClipboardPolicy(vt.ClipboardAllow, true)
	gotClipWrite = ""
	_, _ = term.Write([]byte("\x1b]52;c;" + clipB64 + "\x07"))
	if gotClipWrite != "" {
		t.Errorf("expected clipboard write to be suppressed, got %q", gotClipWrite)
	}

	// OSC 52 read allowed now: verify reply is buffered without deadlock.
	_, _ = term.Write([]byte("\x1b]52;c;?\x07"))
	buf := make([]byte, 128)
	n, err := term.Read(buf)
	if err != nil {
		t.Fatalf("Read OSC 52 reply: %v", err)
	}
	wantClipReply := base64.StdEncoding.EncodeToString([]byte("secret-clip"))
	if !strings.Contains(string(buf[:n]), wantClipReply) {
		t.Errorf("OSC 52 reply = %q, want %q", string(buf[:n]), wantClipReply)
	}

	// OSC 133 semantic prompt marks & navigation.
	_, _ = term.Write([]byte("\x1b]133;A\x07$ \x1b]133;B\x07ls\x1b]133;C\x07\r\nfile.go\r\n\x1b]133;D;42\x07\x1b]133;A\x07$ \x1b]133;B\x07"))
	status, exitCode, hasExit := term.ShellStatus()
	if status != vt.ShellIdle || !hasExit || exitCode != 42 {
		t.Errorf("ShellStatus = (%v,%d,%v), want (Idle,42,true)", status, exitCode, hasExit)
	}
	if gotShellState != vt.ShellIdle || gotExitCode != 42 {
		t.Errorf("OnShellStatus callback = (%v,%d)", gotShellState, gotExitCode)
	}
	cmdPos, hasCmd := term.CommandStartPos()
	if !hasCmd || cmdPos.Col != 2 || cmdPos.Row != 2 {
		t.Errorf("CommandStartPos = (%+v,%v), want (2,2,true)", cmdPos, hasCmd)
	}
	prev, ok := term.PrevPromptRow(2)
	if !ok || prev != 0 {
		t.Errorf("PrevPromptRow(2) = (%d,%v), want (0,true)", prev, ok)
	}
	next, ok := term.NextPromptRow(0)
	if !ok || next != 2 {
		t.Errorf("NextPromptRow(0) = (%d,%v), want (2,true)", next, ok)
	}

	// OSC 4 palette override + OSC 104 reset.
	_, _ = term.Write([]byte("\x1b]4;1;rgb:11/22/33\x07"))
	snap := term.Snapshot()
	if snap.PaletteOverrides[1] != vt.RGBColor(0x11, 0x22, 0x33) {
		t.Errorf("OSC 4 palette[1] = %+v, want RGB(0x11,0x22,0x33)", snap.PaletteOverrides[1])
	}
	_, _ = term.Write([]byte("\x1b]104;1\x07"))
	snap = term.Snapshot()
	if len(snap.PaletteOverrides) != 0 {
		t.Errorf("expected OSC 104 to clear palette override, got %+v", snap.PaletteOverrides)
	}

	// Windows OSC 7 path decoding.
	if got := vt.ParseOSC7("file:///C:/Users/dev/project"); got != "C:/Users/dev/project" {
		t.Errorf("ParseOSC7 Windows = %q", got)
	}
}

func TestLinksOSC8URLsAndFilePaths(t *testing.T) {
	t.Parallel()

	term := vt.New(vt.Options{Cols: 100, Rows: 6})
	defer term.Close()

	_, _ = term.Write([]byte(
		"See https://en.wikipedia.org/wiki/Go_(programming_language). and mailto:hi@ekesti.dev!\r\n" +
			"\x1b]8;id=abc;https://ekesti.dev\x07Click Here\x1b]8;;\x07 in ./vt/cvt_backend.go:42:5\r\n" +
			"error at pkg/app/main.go#L120C4 failed",
	))

	// Auto-detected URL with balanced parens & stripped trailing period.
	sp, ok := term.LinkAt(vt.Pos{Col: 10, Row: 0})
	if !ok || sp.Kind != vt.LinkURL || sp.URL != "https://en.wikipedia.org/wiki/Go_(programming_language)" {
		t.Fatalf("URL span = (%+v,%v)", sp, ok)
	}
	spMail, ok := term.LinkAt(vt.Pos{Col: 68, Row: 0})
	if !ok || spMail.Kind != vt.LinkURL || spMail.URL != "mailto:hi@ekesti.dev" {
		t.Fatalf("mailto span = (%+v,%v)", spMail, ok)
	}

	// Explicit OSC 8 hyperlink with id param.
	hl, ok := term.HyperlinkAt(vt.Pos{Col: 2, Row: 1})
	if !ok || hl.URL != "https://ekesti.dev" || hl.ID() != "abc" {
		t.Fatalf("OSC 8 hyperlink = (%+v,%v)", hl, ok)
	}

	// File path with :line:col anchor.
	fp, ok := term.LinkAt(vt.Pos{Col: 20, Row: 1})
	if !ok || fp.Kind != vt.LinkFilePath || fp.Path != "./vt/cvt_backend.go" || fp.Line != 42 || fp.Col != 5 {
		t.Fatalf("file path span = (%+v,%v)", fp, ok)
	}

	// File path with #LlineCcol anchor.
	fp2, ok := term.LinkAt(vt.Pos{Col: 14, Row: 2})
	if !ok || fp2.Kind != vt.LinkFilePath || fp2.Path != "pkg/app/main.go" || fp2.Line != 120 || fp2.Col != 4 {
		t.Fatalf("file path #L span = (%+v,%v)", fp2, ok)
	}

	// Custom LinkProvider.
	term.SetLinkProvider(func(row int, text string) []vt.LinkSpan {
		if idx := strings.Index(text, "failed"); idx >= 0 {
			return []vt.LinkSpan{{StartCol: idx, EndCol: idx + 5, URL: "custom://failed"}}
		}
		return nil
	})
	cp, ok := term.LinkAt(vt.Pos{Col: 34, Row: 2})
	if !ok || cp.Kind != vt.LinkCustom || cp.URL != "custom://failed" {
		t.Fatalf("custom provider span = (%+v,%v)", cp, ok)
	}
}

func TestInputEncodingXtermKittyMousePasteFocus(t *testing.T) {
	t.Parallel()

	term := vt.New(vt.Options{Cols: 40, Rows: 10})
	defer term.Close()

	// Normal arrow vs app cursor keys (?1h).
	if got := string(term.EncodeKey(vt.KeyEvent{Code: vt.KeyUp})); got != "\x1b[A" {
		t.Errorf("Up = %q, want \\x1b[A", got)
	}
	_, _ = term.Write([]byte("\x1b[?1h"))
	if !term.Modes().AppCursorKeys {
		t.Errorf("expected AppCursorKeys true")
	}
	if got := string(term.EncodeKey(vt.KeyEvent{Code: vt.KeyUp})); got != "\x1bOA" {
		t.Errorf("App Up = %q, want \\x1bOA", got)
	}

	// Ctrl+C and Ctrl+Left.
	if got := string(term.EncodeKey(vt.KeyEvent{Code: 'c', Mod: vt.ModCtrl})); got != "\x03" {
		t.Errorf("Ctrl+C = %q, want \\x03", got)
	}
	if got := string(term.EncodeKey(vt.KeyEvent{Code: vt.KeyLeft, Mod: vt.ModCtrl})); got != "\x1b[1;5D" {
		t.Errorf("Ctrl+Left = %q, want \\x1b[1;5D", got)
	}

	// Kitty keyboard protocol (disambiguate + event types = 3).
	_, _ = term.Write([]byte("\x1b[>3u"))
	if got := string(term.EncodeKey(vt.KeyEvent{Code: vt.KeyEscape})); got != "\x1b[27u" {
		t.Errorf("Kitty Escape = %q, want \\x1b[27u", got)
	}
	if got := string(term.EncodeKey(vt.KeyEvent{Code: 'a', Mod: vt.ModCtrl, Release: true})); got != "\x1b[97;5:3u" {
		t.Errorf("Kitty Ctrl+A release = %q, want \\x1b[97;5:3u", got)
	}
	_, _ = term.Write([]byte("\x1b[<u"))

	// Bracketed paste (?2004h).
	if got := string(term.EncodePaste("hi")); got != "hi" {
		t.Errorf("plain paste = %q", got)
	}
	_, _ = term.Write([]byte("\x1b[?2004h"))
	if !term.Modes().BracketedPaste {
		t.Errorf("expected BracketedPaste true")
	}
	if got := string(term.EncodePaste("hi")); got != "\x1b[200~hi\x1b[201~" {
		t.Errorf("bracketed paste = %q", got)
	}

	// Focus events (?1004h).
	if got := term.EncodeFocus(true); len(got) != 0 {
		t.Errorf("focus before ?1004h = %q, want empty", got)
	}
	_, _ = term.Write([]byte("\x1b[?1004h"))
	if got := string(term.EncodeFocus(true)); got != "\x1b[I" {
		t.Errorf("focus in = %q, want \\x1b[I", got)
	}
	if got := string(term.EncodeFocus(false)); got != "\x1b[O" {
		t.Errorf("focus out = %q, want \\x1b[O", got)
	}

	// SGR mouse (?1000h + ?1006h).
	_, _ = term.Write([]byte("\x1b[?1000h\x1b[?1006h"))
	if !term.Modes().MouseTracking() || !term.Modes().MouseSGR {
		t.Errorf("expected MouseTracking+MouseSGR")
	}
	if got := string(term.EncodeMouse(vt.MouseEvent{Action: vt.MousePress, Button: vt.MouseLeft, Col: 4, Row: 2})); got != "\x1b[<0;5;3M" {
		t.Errorf("SGR press = %q, want \\x1b[<0;5;3M", got)
	}
	if got := string(term.EncodeMouse(vt.MouseEvent{Action: vt.MouseRelease, Button: vt.MouseLeft, Col: 4, Row: 2})); got != "\x1b[<0;5;3m" {
		t.Errorf("SGR release = %q, want \\x1b[<0;5;3m", got)
	}
	_, _ = term.Write([]byte("\x1b[?1000l\x1b[?1006l"))

	// Alternate scroll (?1007h on alt screen) sends Up/Down on wheel.
	_, _ = term.Write([]byte("\x1b[?1049h\x1b[?1007h"))
	if !term.Modes().AlternateScroll {
		t.Errorf("expected AlternateScroll true")
	}
	if got := string(term.EncodeMouse(vt.MouseEvent{Action: vt.MouseWheel, Button: vt.MouseWheelUp})); got != "\x1bOA" {
		t.Errorf("alt scroll wheel up = %q, want \\x1bOA", got)
	}
}

func TestDSRAndDAQueriesNeverDeadlock(t *testing.T) {
	t.Parallel()

	term := vt.New(vt.Options{Cols: 40, Rows: 10})
	defer term.Close()

	done := make(chan struct{})
	go func() {
		defer close(done)
		// Write DSR cursor report + DA1 + OSC 10 color query without any concurrent reader!
		_, _ = term.Write([]byte("abc\x1b[6n\x1b[c\x1b]10;?\x07"))
	}()

	select {
	case <-done:
	case <-time.After(2 * time.Second):
		t.Fatal("Write deadlocked waiting on emulator response pipe")
	}

	var out bytes.Buffer
	buf := make([]byte, 256)
	deadline := time.After(2 * time.Second)
	for !strings.Contains(out.String(), "\x1b]10;") {
		readCh := make(chan int, 1)
		go func() {
			n, _ := term.Read(buf)
			readCh <- n
		}()
		select {
		case n := <-readCh:
			if n == 0 {
				t.Fatalf("unexpected EOF, got %q", out.String())
			}
			out.Write(buf[:n])
		case <-deadline:
			t.Fatalf("timed out waiting for responses, got %q", out.String())
		}
	}

	got := out.String()
	if !strings.Contains(got, "\x1b[1;4R") {
		t.Errorf("missing DSR cursor position report in %q", got)
	}
	if !strings.Contains(got, "\x1b[?") {
		t.Errorf("missing DA1 response in %q", got)
	}
}

func TestConcurrentStress(t *testing.T) {
	t.Parallel()

	term := vt.New(vt.Options{Cols: 40, Rows: 12, ScrollbackLines: 200})
	defer term.Close()

	var wg sync.WaitGroup
	stop := make(chan struct{})

	// Writer goroutine.
	wg.Add(1)
	go func() {
		defer wg.Done()
		for i := 0; i < 200; i++ {
			_, _ = fmt.Fprintf(term, "\x1b[32mline %d\x1b[0m https://ekesti.dev/%d\r\n", i, i)
		}
		close(stop)
	}()

	// Snapshotter goroutine.
	wg.Add(1)
	go func() {
		defer wg.Done()
		var snap vt.Snapshot
		for {
			select {
			case <-stop:
				return
			default:
				term.SnapshotInto(&snap)
			}
		}
	}()

	// Resizer + scroller + searcher goroutine.
	wg.Add(1)
	go func() {
		defer wg.Done()
		i := 0
		for {
			select {
			case <-stop:
				return
			default:
				i++
				if i%10 == 0 {
					term.Resize(30+(i%20), 8+(i%6))
				}
				term.ScrollBy(1)
				_ = term.Search("line", vt.SearchOptions{})
				_ = term.EncodeKey(vt.KeyEvent{Code: vt.KeyEnter})
			}
		}
	}()

	wg.Wait()
}

func FuzzTerminalWrite(f *testing.F) {
	seeds := [][]byte{
		[]byte("hello world\r\n"),
		[]byte("\x1b[38;2;255;0;128mcolored\x1b[0m"),
		[]byte("\x1b]8;;https://ekesti.dev\x07link\x1b]8;;\x07"),
		[]byte("\x1b[?1049h\x1b[2J\x1b[Halt\x1b[?1049l"),
		[]byte("\x1b]133;A\x07$ \x1b]133;B\x07cmd\x1b]133;C\x07\r\n\x1b]133;D;0\x07"),
		[]byte("\x1b[6n\x1b[c\x1b]52;c;?\x07"),
		[]byte("世界😀👨‍👩‍👧‍👦\x1b[2D\x1b[P"),
	}
	for _, s := range seeds {
		f.Add(s)
	}

	f.Fuzz(func(t *testing.T, data []byte) {
		term := vt.New(vt.Options{Cols: 20, Rows: 6, ScrollbackLines: 20})
		defer term.Close()

		_, _ = term.Write(data)
		snap := term.Snapshot()
		if snap.Cols != 20 || snap.Rows != 6 || len(snap.Cells) != 120 {
			t.Fatalf("invalid snapshot geometry: %dx%d cells=%d", snap.Cols, snap.Rows, len(snap.Cells))
		}
		_ = term.SelectedText(term.SelectAll())
		_ = term.DetectLinksInRow(0)
	})
}
