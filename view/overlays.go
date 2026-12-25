package view

import (
	"fmt"

	"ekesti.dev/etch-terminal/pty"
	"ekesti.dev/etch-terminal/vt"
	"ekesti.dev/etch/ui"
)

// SearchBarParts exposes headless search state and actions for RenderSearchBar.
type SearchBarParts struct {
	Query       string
	Options     vt.SearchOptions
	MatchIndex  int // 1-based active match, or 0 if none
	MatchCount  int
	Error       error
	Theme       *Theme
	SetQuery    func(string)
	SetOptions  func(vt.SearchOptions)
	ToggleCase  func()
	ToggleRegex func()
	ToggleWord  func()
	Next        func()
	Prev        func()
	Close       func()
}

// ContextMenuParts exposes headless state and actions for RenderContextMenu.
type ContextMenuParts struct {
	Open         bool
	Pos          vt.Pos
	AnchorX      float32
	AnchorY      float32
	HasSelection bool
	SelectedText string
	Link         vt.LinkSpan
	HasLink      bool
	Theme        *Theme
	Copy         func()
	Paste        func()
	SelectAll    func()
	ClearScreen  func()
	OpenSearch   func()
	OpenLink     func()
	Dismiss      func()
}

// ExitBannerParts exposes process exit state and actions for RenderExitBanner.
type ExitBannerParts struct {
	Status  pty.ExitStatus
	Theme   *Theme
	Dismiss func()
}

// ScrollbarParts exposes scrollback geometry and jump helpers for RenderScrollbar.
type ScrollbarParts struct {
	ScrollOffset  int
	ScrollbackLen int
	VisibleRows   int
	AtBottom      bool
	ThumbFraction float32 // thumb height / track height in (0, 1]
	ThumbPos      float32 // 0 = top (oldest), 1 = bottom (live)
	Theme         *Theme
	SetOffset     func(lines int)
	ScrollToEnd   func()
}

func (ctrl *termCtrl) renderOverlays(c *ui.Ctx) {
	// 1. Optional custom scrollbar hook.
	if ctrl.opts.RenderScrollbar != nil && !ctrl.opts.HideScrollbar {
		ctrl.refreshSnapshot()
		if !ctrl.snap.AltScreen && ctrl.snap.ScrollbackLen > 0 {
			total := ctrl.snap.ScrollbackLen + ctrl.snap.Rows
			thumbFrac := float32(ctrl.snap.Rows) / float32(max(total, 1))
			thumbPos := float32(1)
			if ctrl.snap.ScrollbackLen > 0 {
				thumbPos = 1 - float32(ctrl.snap.ScrollOffset)/float32(ctrl.snap.ScrollbackLen)
			}
			ctrl.opts.RenderScrollbar(c, &ScrollbarParts{
				ScrollOffset:  ctrl.snap.ScrollOffset,
				ScrollbackLen: ctrl.snap.ScrollbackLen,
				VisibleRows:   ctrl.snap.Rows,
				AtBottom:      ctrl.snap.ScrollOffset == 0,
				ThumbFraction: clamp01f(thumbFrac),
				ThumbPos:      clamp01f(thumbPos),
				Theme:         &ctrl.theme,
				SetOffset: func(lines int) {
					ctrl.setScrollOffset(lines)
				},
				ScrollToEnd: func() {
					ctrl.scrollToBottom()
				},
			})
		}
	}

	// 2. Search overlay bar.
	if ctrl.searchOpen {
		matchIdx := 0
		if ctrl.search.Total() > 0 && ctrl.search.Active >= 0 {
			matchIdx = ctrl.search.Active + 1
		}
		parts := &SearchBarParts{
			Query:      ctrl.search.Query,
			Options:    ctrl.search.Options,
			MatchIndex: matchIdx,
			MatchCount: ctrl.search.Total(),
			Error:      ctrl.searchErr,
			Theme:      &ctrl.theme,
			SetQuery: func(q string) {
				ctrl.runSearch(q, ctrl.search.Options, true)
			},
			SetOptions: func(o vt.SearchOptions) {
				ctrl.runSearch(ctrl.search.Query, o, true)
			},
			ToggleCase: func() {
				o := ctrl.search.Options
				o.CaseSensitive = !o.CaseSensitive
				ctrl.runSearch(ctrl.search.Query, o, true)
			},
			ToggleRegex: func() {
				o := ctrl.search.Options
				o.Regex = !o.Regex
				ctrl.runSearch(ctrl.search.Query, o, true)
			},
			ToggleWord: func() {
				o := ctrl.search.Options
				o.WholeWord = !o.WholeWord
				ctrl.runSearch(ctrl.search.Query, o, true)
			},
			Next: func() {
				ctrl.findNext()
			},
			Prev: func() {
				ctrl.findPrev()
			},
			Close: func() {
				ctrl.closeSearch()
			},
		}
		if ctrl.opts.RenderSearchBar != nil {
			ctrl.opts.RenderSearchBar(c, parts)
		} else if ctrl.opts.DefaultOverlays {
			renderDefaultSearchBar(c, parts)
		}
	}

	// 3. Context menu overlay.
	if ctrl.ctxMenuOpen {
		selText := ctrl.selectedText()
		parts := &ContextMenuParts{
			Open:         true,
			Pos:          ctrl.ctxMenuPos,
			AnchorX:      ctrl.ctxMenuX,
			AnchorY:      ctrl.ctxMenuY,
			HasSelection: selText != "",
			SelectedText: selText,
			Link:         ctrl.ctxMenuLink,
			HasLink:      ctrl.ctxMenuHasLink,
			Theme:        &ctrl.theme,
			Copy: func() {
				ctrl.copySelection()
				ctrl.dismissContextMenu()
			},
			Paste: func() {
				ctrl.pasteFromClipboard()
				ctrl.dismissContextMenu()
			},
			SelectAll: func() {
				ctrl.selectAll()
				ctrl.dismissContextMenu()
			},
			ClearScreen: func() {
				ctrl.clearScreen()
				ctrl.dismissContextMenu()
			},
			OpenSearch: func() {
				ctrl.dismissContextMenu()
				ctrl.openSearch("")
			},
			OpenLink: func() {
				if ctrl.ctxMenuHasLink && ctrl.opts.OnHyperlink != nil {
					ctrl.opts.OnHyperlink(ctrl.ctxMenuLink)
				}
				ctrl.dismissContextMenu()
			},
			Dismiss: func() {
				ctrl.dismissContextMenu()
			},
		}
		if ctrl.opts.RenderContextMenu != nil {
			ctrl.opts.RenderContextMenu(c, parts)
		} else if ctrl.opts.DefaultOverlays {
			renderDefaultContextMenu(c, parts)
		}
	}

	// 4. Process exit banner.
	if exitSt, exited := ctrl.exitSnapshot(); exited && !ctrl.exitBannerDismissed {
		parts := &ExitBannerParts{
			Status: exitSt,
			Theme:  &ctrl.theme,
			Dismiss: func() {
				ctrl.exitBannerDismissed = true
				ctrl.bumpOverlay()
			},
		}
		if ctrl.opts.RenderExitBanner != nil {
			ctrl.opts.RenderExitBanner(c, parts)
		} else if ctrl.opts.DefaultOverlays {
			renderDefaultExitBanner(c, parts)
		}
	}
}

func renderDefaultSearchBar(c *ui.Ctx, p *SearchBarParts) {
	statusText := fmt.Sprintf("Find: %q (%d/%d)", p.Query, p.MatchIndex, p.MatchCount)
	if p.Error != nil {
		statusText = fmt.Sprintf("Find: %q (invalid regex)", p.Query)
	}
	ui.Row(c).
		Absolute().
		Inset(ui.Edge{Top: 8, Right: 14}).
		Bg(p.Theme.OverlayBg).
		Border(ui.Border{Width: 1, Color: p.Theme.OverlayBorder}).
		Radius(6).
		PadXY(10, 6).
		Gap(6).
		Cross(ui.AlignCenter).
		Body(func() {
			fg := p.Theme.OverlayFg
			if p.Error != nil {
				fg = p.Theme.Error
			}
			ui.Text(c, statusText).Fg(fg)
			pillBtn := func(label string, active bool, fn func()) {
				bg := p.Theme.BadgeBg
				txtFg := p.Theme.BadgeFg
				if active {
					bg = p.Theme.Link.WithAlpha(0.28)
					txtFg = p.Theme.Link
				}
				ui.Box(c).PadXY(6, 2).Radius(4).Bg(bg).OnClick(func(ev *ui.InputEvent) {
					fn()
					ev.StopPropagation()
				}).Body(func() {
					ui.Text(c, label).Fg(txtFg)
				})
			}
			pillBtn("Aa", p.Options.CaseSensitive, p.ToggleCase)
			pillBtn(".*", p.Options.Regex, p.ToggleRegex)
			pillBtn("Prev", false, p.Prev)
			pillBtn("Next", false, p.Next)
			pillBtn("×", false, p.Close)
		})
}

func renderDefaultContextMenu(c *ui.Ctx, p *ContextMenuParts) {
	ui.Col(c).
		Absolute().
		Pos(max(p.AnchorX, 4), max(p.AnchorY, 4)).
		Bg(p.Theme.OverlayBg).
		Border(ui.Border{Width: 1, Color: p.Theme.OverlayBorder}).
		Radius(6).
		PadXY(4, 4).
		Gap(2).
		Body(func() {
			item := func(label string, enabled bool, fn func()) {
				fg := p.Theme.OverlayFg
				if !enabled {
					fg = p.Theme.OverlayMuted
				}
				row := ui.Row(c).PadXY(10, 4).Radius(4)
				if enabled {
					row = row.OnClick(func(ev *ui.InputEvent) {
						fn()
						ev.StopPropagation()
					})
				}
				row.Body(func() {
					ui.Text(c, label).Fg(fg)
				})
			}
			item("Copy", p.HasSelection, p.Copy)
			item("Paste", true, p.Paste)
			item("Select All", true, p.SelectAll)
			item("Find...", true, p.OpenSearch)
			item("Clear Screen", true, p.ClearScreen)
			if p.HasLink {
				item("Open Link", true, p.OpenLink)
			}
		})
}

func renderDefaultExitBanner(c *ui.Ctx, p *ExitBannerParts) {
	msg := fmt.Sprintf("Process exited with code %d", p.Status.Code)
	accent := p.Theme.Success
	if p.Status.Code != 0 {
		accent = p.Theme.Error
	}
	if p.Status.Signal != nil {
		msg = fmt.Sprintf("Process terminated by signal %v (code %d)", p.Status.Signal, p.Status.Code)
		accent = p.Theme.Warning
	}
	ui.Row(c).
		Absolute().
		Inset(ui.Edge{Left: 12, Right: 12, Bottom: 10}).
		Bg(p.Theme.OverlayBg).
		Border(ui.Border{Width: 1, Color: accent.WithAlpha(0.45)}).
		Radius(6).
		PadXY(12, 6).
		Gap(10).
		Cross(ui.AlignCenter).
		Body(func() {
			ui.Text(c, msg).Fg(accent)
			ui.Box(c).PadXY(6, 2).Radius(4).Bg(p.Theme.BadgeBg).OnClick(func(ev *ui.InputEvent) {
				p.Dismiss()
				ev.StopPropagation()
			}).Body(func() {
				ui.Text(c, "Dismiss").Fg(p.Theme.BadgeFg)
			})
		})
}
