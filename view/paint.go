package view

import (
	"ekesti.dev/etch-terminal/vt"
	"ekesti.dev/etch/gfx/geom"
	"ekesti.dev/etch/ui"
)

// paintViewport renders the entire visible terminal grid, selection highlights,
// search matches, hyperlink underlines, IME composition preedit, and optional
// scrollbar onto a single GPU canvas with per-row dirty caching.
func (ctrl *termCtrl) paintViewport(cv *ui.Canvas, rect geom.RectF) {
	if ctrl.eng == nil || rect.W <= 0 || rect.H <= 0 {
		return
	}
	if scale := cv.Scale(); scale > 0 {
		ctrl.lastScale = scale
	}

	ctrl.snapMu.Lock()
	ctrl.eng.SnapshotInto(&ctrl.snap)
	snap := &ctrl.snap
	ctrl.snapMu.Unlock()

	if snap.Rows <= 0 || snap.Cols <= 0 {
		return
	}

	// Keep active search highlights synced as live terminal output arrives.
	if ctrl.searchOpen && ctrl.search.Query != "" && snap.Gen != ctrl.searchGen {
		matches, err := ctrl.eng.SearchWithError(ctrl.search.Query, ctrl.search.Options)
		ctrl.searchErr = err
		ctrl.searchGen = snap.Gen
		ctrl.search.SetMatches(ctrl.search.Query, ctrl.search.Options, matches)
	}

	ox, oy := ctrl.gridOrigin()
	rx := float32(rect.X)
	ry := float32(rect.Y)
	rw := float32(rect.W)
	rh := float32(rect.H)

	// Fill dynamic OSC 11 background if overridden.
	_, defBg, _ := resolvedDefaultColors(snap, &ctrl.theme)
	if defBg != ctrl.theme.Background {
		cv.FillRect(rect, defBg)
	}

	// Optional unfocused dimming.
	dimmed := ctrl.opts.DimUnfocused > 0 && ctrl.opts.DimUnfocused < 1 && ctrl.hasFocusState && !ctrl.lastFocused
	if dimmed {
		cv.PushOpacity(ctrl.opts.DimUnfocused)
		defer cv.PopOpacity()
	}

	gridX := rx + ox
	gridY := ry + oy
	charW := ctrl.charW
	cellH := ctrl.cellH
	textOff := ctrl.cache.textOff
	themeHash := computeThemeRenderHash(&ctrl.theme, snap)

	// 1. Render all visible rows using per-row cached compiled runs.
	for y := 0; y < snap.Rows; y++ {
		rowY := gridY + float32(y)*cellH
		if rowY+cellH < ry || rowY > ry+rh {
			continue
		}
		cr := ctrl.cache.rowFor(ctrl.ts, snap, y, &ctrl.theme, themeHash)
		if cr == nil {
			continue
		}

		// Background color runs.
		for _, bg := range cr.bgRuns {
			cv.FillRect(geom.RectF{
				X: float64(gridX + float32(bg.startCol)*charW),
				Y: float64(rowY),
				W: float64(float32(bg.endCol-bg.startCol) * charW),
				H: float64(cellH),
			}, bg.color)
		}

		// Search match highlights on this row.
		if ctrl.searchOpen && ctrl.search.Total() > 0 {
			ctrl.paintRowSearchMatches(cv, snap, y, gridX, rowY, charW, cellH)
		}

		// Selection highlight on this row.
		if !ctrl.sel.IsEmpty() {
			ctrl.paintRowSelection(cv, snap, y, gridX, rowY, charW, cellH)
		}

		// Coalesced text runs.
		for _, tr := range cr.textRuns {
			if tr.layout != nil {
				cv.DrawText(gridX+float32(tr.startCol)*charW, rowY+textOff, tr.layout, tr.fg)
			}
		}

		// Crisp geometric box-drawing and block elements.
		for _, bc := range cr.boxCells {
			paintBoxDrawOrBlock(cv, bc.r, gridX+float32(bc.col)*charW, rowY, charW, cellH, bc.fg)
		}

		// Underlines (single/double/curly/dotted/dashed) and strikethrough.
		for _, dec := range cr.decorations {
			x0 := gridX + float32(dec.startCol)*charW
			x1 := gridX + float32(dec.endCol)*charW
			if dec.underline != vt.UnderlineNone {
				paintUnderline(cv, dec.underline, x0, x1, rowY+cellH, cellH, dec.ulColor)
			}
			if dec.strike {
				sy := snapDPR(rowY+cellH*0.52, cv.Scale())
				cv.FillRect(geom.RectF{
					X: float64(x0),
					Y: float64(sy),
					W: float64(x1 - x0),
					H: 1,
				}, dec.strikeColor)
			}
		}
	}

	// 2. Hovered hyperlink underline (Cmd/Ctrl+hover or explicit OSC 8 hover).
	if ctrl.hoverLinkActive {
		if viewRow, ok := vt.BufferToViewportRow(ctrl.hoverLink.Row, snap.ScrollOffset, snap.Rows); ok {
			rowY := gridY + float32(viewRow)*cellH
			x0 := gridX + float32(ctrl.hoverLink.StartCol)*charW
			x1 := gridX + float32(ctrl.hoverLink.EndCol+1)*charW
			ulStyle := vt.UnderlineSingle
			if !ctrl.hoverLinkMod {
				ulStyle = vt.UnderlineDotted
			}
			paintUnderline(cv, ulStyle, x0, x1, rowY+cellH, cellH, ctrl.theme.Link)
		}
	}

	// 3. IME composition preedit overlay anchored at the live cursor cell.
	if ctrl.ime.hasMarked() {
		ctrl.paintIMEOverlay(cv, snap, gridX, gridY, charW, cellH, textOff)
	}

	// 4. Built-in scrollback scrollbar (when scrollback exists & not in alt screen).
	if !ctrl.opts.HideScrollbar && ctrl.opts.RenderScrollbar == nil && !snap.AltScreen && snap.ScrollbackLen > 0 {
		ctrl.paintScrollbar(cv, snap, rx, ry, rw, rh)
	}
}

func (ctrl *termCtrl) paintRowSelection(cv *ui.Canvas, snap *vt.Snapshot, viewRow int, gridX, rowY, charW, cellH float32) {
	bufRow := vt.ViewportToBufferRow(viewRow, snap.ScrollOffset)
	start, end := ctrl.sel.Normalized()
	if bufRow < start.Row || bufRow > end.Row {
		return
	}

	var c0, c1 int
	switch ctrl.sel.Mode {
	case vt.SelectionBlock:
		c0, c1 = start.Col, end.Col
	case vt.SelectionLine:
		c0, c1 = 0, snap.Cols-1
	default:
		if start.Row == end.Row {
			c0, c1 = start.Col, end.Col
		} else if bufRow == start.Row {
			c0, c1 = start.Col, snap.Cols-1
		} else if bufRow == end.Row {
			c0, c1 = 0, end.Col
		} else {
			c0, c1 = 0, snap.Cols-1
		}
	}
	if c0 < 0 {
		c0 = 0
	}
	if c1 >= snap.Cols {
		c1 = snap.Cols - 1
	}
	if c1 < c0 {
		return
	}
	cv.FillRect(geom.RectF{
		X: float64(gridX + float32(c0)*charW),
		Y: float64(rowY),
		W: float64(float32(c1-c0+1) * charW),
		H: float64(cellH),
	}, ctrl.theme.SelectionBg)
}

func (ctrl *termCtrl) paintRowSearchMatches(cv *ui.Canvas, snap *vt.Snapshot, viewRow int, gridX, rowY, charW, cellH float32) {
	bufRow := vt.ViewportToBufferRow(viewRow, snap.ScrollOffset)
	for i, m := range ctrl.search.Matches {
		if m.End.Row < bufRow || m.Start.Row > bufRow {
			continue
		}
		c0 := 0
		if bufRow == m.Start.Row {
			c0 = m.Start.Col
		}
		c1 := snap.Cols - 1
		if bufRow == m.End.Row {
			c1 = m.End.Col
		}
		if c0 < 0 {
			c0 = 0
		}
		if c1 >= snap.Cols {
			c1 = snap.Cols - 1
		}
		if c1 < c0 {
			continue
		}
		col := ctrl.theme.SearchMatchBg
		if i == ctrl.search.Active {
			col = ctrl.theme.SearchActiveBg
		}
		cv.FillRoundedRect(geom.RectF{
			X: float64(gridX + float32(c0)*charW),
			Y: float64(rowY + 1),
			W: float64(float32(c1-c0+1) * charW),
			H: float64(max(cellH-2, 4)),
		}, [4]float32{2, 2, 2, 2}, col)
	}
}

func (ctrl *termCtrl) paintIMEOverlay(cv *ui.Canvas, snap *vt.Snapshot, gridX, gridY, charW, cellH, textOff float32) {
	col, viewRow, visible := snap.VisibleCursor()
	if !visible {
		return
	}
	marked := ctrl.ime.marked
	if marked == "" {
		return
	}
	x := gridX + float32(col)*charW
	y := gridY + float32(viewRow)*cellH
	lay := ctrl.cache.shape(ctrl.ts, marked, ctrl.theme.Font)
	w := float32(utf16Len(marked)) * charW
	if lay != nil && lay.Width > w {
		w = lay.Width
	}
	w = max(w, charW)

	cv.FillRect(geom.RectF{
		X: float64(x),
		Y: float64(y),
		W: float64(w + 2),
		H: float64(cellH),
	}, ctrl.theme.OverlayBg)
	if lay != nil {
		cv.DrawText(x, y+textOff, lay, ctrl.theme.Foreground)
	}
	cv.FillRect(geom.RectF{
		X: float64(x),
		Y: float64(y + cellH - 2),
		W: float64(w + 2),
		H: 2,
	}, ctrl.theme.MarkedUnderline)
}

func (ctrl *termCtrl) scrollbarThumbRect(snap *vt.Snapshot, rx, ry, rw, rh float32) (track, thumb geom.RectF, ok bool) {
	if snap == nil || snap.AltScreen || snap.ScrollbackLen <= 0 || rh <= 8 {
		return geom.RectF{}, geom.RectF{}, false
	}
	trackX := rx + rw - scrollbarWidth
	track = geom.RectF{
		X: float64(trackX),
		Y: float64(ry + 2),
		W: float64(scrollbarWidth),
		H: float64(rh - 4),
	}
	totalLines := float32(snap.ScrollbackLen + snap.Rows)
	trackH := float32(track.H)
	thumbH := max((float32(snap.Rows)/max(totalLines, 1))*trackH, scrollbarMinThumb)
	if thumbH > trackH {
		thumbH = trackH
	}
	// ScrollOffset == 0 -> bottom of track; ScrollOffset == ScrollbackLen -> top of track.
	fracFromTop := 1.0 - float32(snap.ScrollOffset)/float32(max(snap.ScrollbackLen, 1))
	thumbY := float32(track.Y) + fracFromTop*(trackH-thumbH)
	thumb = geom.RectF{
		X: float64(trackX + 1.5),
		Y: float64(thumbY),
		W: float64(scrollbarWidth - 3),
		H: float64(thumbH),
	}
	return track, thumb, true
}

func (ctrl *termCtrl) paintScrollbar(cv *ui.Canvas, snap *vt.Snapshot, rx, ry, rw, rh float32) {
	track, thumb, ok := ctrl.scrollbarThumbRect(snap, rx, ry, rw, rh)
	if !ok {
		return
	}
	cv.FillRect(track, ctrl.theme.ScrollbarTrack)
	thumbCol := ctrl.theme.ScrollbarThumb
	if ctrl.scrollbarHover || ctrl.scrollbarDrag {
		thumbCol = ctrl.theme.ScrollbarThumbHover
	}
	r := float32(thumb.W) * 0.5
	cv.FillRoundedRect(thumb, [4]float32{r, r, r, r}, thumbCol)
}
