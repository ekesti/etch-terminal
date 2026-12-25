package view

import (
	"encoding/binary"
	"hash/fnv"
	"math"
	"strings"
	"unicode/utf8"

	"ekesti.dev/etch-terminal/vt"
	"ekesti.dev/etch/gfx/text"
	"ekesti.dev/etch/ui"
)

const defaultRunShapeCacheCap = 1024

type shapeKey struct {
	hash     uint64
	length   int
	fontSize uint32
	weight   int
	italic   bool
	family   string
}

type shapeEntry struct {
	text   string
	layout *text.Layout
	tick   uint64
}

type bgRun struct {
	startCol int
	endCol   int // exclusive
	color    ui.Color
}

type textRun struct {
	startCol int
	text     string
	style    text.Style
	fg       ui.Color
	layout   *text.Layout
}

type boxCell struct {
	col int
	r   rune
	fg  ui.Color
}

type decoRun struct {
	startCol    int
	endCol      int // exclusive
	underline   vt.UnderlineStyle
	ulColor     ui.Color
	strike      bool
	strikeColor ui.Color
}

type cachedRow struct {
	valid       bool
	gen         uint64
	cols        int
	themeHash   uint64
	tsGen       uint64
	bgRuns      []bgRun
	textRuns    []textRun
	boxCells    []boxCell
	decorations []decoRun
}

// terminalRenderCache caches monospace cell metrics, shaped text.Layouts, and
// per-row compiled draw lists keyed by vt.Snapshot.RowGens[y].
type terminalRenderCache struct {
	shapeCap int
	tick     uint64
	shapes   map[shapeKey]*shapeEntry

	rows []cachedRow

	charW   float32
	cellH   float32
	textOff float32
	style   text.Style
	tsGen   uint64

	sb strings.Builder
}

func newTerminalRenderCache() *terminalRenderCache {
	return &terminalRenderCache{
		shapeCap: defaultRunShapeCacheCap,
		shapes:   make(map[shapeKey]*shapeEntry, defaultRunShapeCacheCap),
		charW:    8,
		cellH:    18,
	}
}

// syncMetrics computes exact monospace cell width and height from Etch's text
// shaping system, invalidating caches when font style or text generation changes.
func (c *terminalRenderCache) syncMetrics(ts *text.System, style text.Style) (charW, cellH float32) {
	var tsGen uint64
	if ts != nil {
		tsGen = ts.Generation()
		if tsGen != c.tsGen {
			clear(c.shapes)
			c.tsGen = tsGen
			c.style = text.Style{}
		}
	}
	if style == c.style && c.charW > 0 && c.cellH > 0 {
		return c.charW, c.cellH
	}
	c.style = style
	size := style.FontSize()
	lh := size * 1.35
	if style.LineHeight > 0 {
		lh = size * style.LineHeight
	}
	cw := size * 0.6
	measuredH := size * 1.2
	if ts != nil {
		w, h, _, _ := ts.Measure(text.Params{
			Text:   "MMMMMMMM",
			Style:  style,
			NoWrap: true,
		})
		if w > 0 {
			cw = w / 8
		}
		if h > 0 {
			measuredH = h
			lh = max(lh, h)
		}
	}
	c.charW = max(cw, 4)
	c.cellH = max(float32(math.Ceil(float64(lh))), 10)
	c.textOff = max((c.cellH-measuredH)*0.5, 0)
	return c.charW, c.cellH
}

func (c *terminalRenderCache) shape(ts *text.System, s string, style text.Style) *text.Layout {
	if ts == nil || s == "" {
		return nil
	}
	if gen := ts.Generation(); gen != c.tsGen {
		clear(c.shapes)
		c.tsGen = gen
	}
	k := makeShapeKey(s, style)
	if e, ok := c.shapes[k]; ok && e.text == s {
		c.tick++
		e.tick = c.tick
		return e.layout
	}
	lay := ts.Layout(text.Params{
		Text:       s,
		Style:      style,
		NoWrap:     true,
		KeepSpaces: true,
	})
	if len(c.shapes) >= c.shapeCap {
		c.evictOldest()
	}
	c.tick++
	c.shapes[k] = &shapeEntry{
		text:   s,
		layout: lay,
		tick:   c.tick,
	}
	return lay
}

func (c *terminalRenderCache) evictOldest() {
	var oldestKey shapeKey
	oldestTick := ^uint64(0)
	for k, e := range c.shapes {
		if e.tick < oldestTick {
			oldestTick = e.tick
			oldestKey = k
		}
	}
	delete(c.shapes, oldestKey)
}

func makeShapeKey(s string, style text.Style) shapeKey {
	h := fnv.New64a()
	_, _ = h.Write([]byte(s))
	return shapeKey{
		hash:     h.Sum64(),
		length:   len(s),
		fontSize: math.Float32bits(style.FontSize()),
		weight:   style.Weight,
		italic:   style.Italic,
		family:   style.Family,
	}
}

func computeThemeRenderHash(th *Theme, snap *vt.Snapshot) uint64 {
	h := fnv.New64a()
	var buf [8]byte
	writeU64 := func(v uint64) {
		binary.LittleEndian.PutUint64(buf[:], v)
		_, _ = h.Write(buf[:])
	}
	writeColor := func(col ui.Color) {
		r, g, b, a := col.RGBA()
		writeU64(uint64(math.Float32bits(r)) | (uint64(math.Float32bits(g)) << 32))
		writeU64(uint64(math.Float32bits(b)) | (uint64(math.Float32bits(a)) << 32))
	}
	_, _ = h.Write([]byte(th.Font.Family))
	writeU64(uint64(math.Float32bits(th.Font.FontSize())))
	writeU64(uint64(th.Font.Weight))
	if th.Font.Italic {
		writeU64(1)
	}
	writeU64(math.Float64bits(th.MinimumContrast))
	if th.BoldIsBright {
		writeU64(1)
	}
	defFg, defBg, _ := resolvedDefaultColors(snap, th)
	writeColor(defFg)
	writeColor(defBg)
	for i := range th.Palette {
		writeColor(th.Palette[i])
	}
	if snap != nil && len(snap.PaletteOverrides) > 0 {
		// Mix sorted-independent XOR/sum for OSC 4 overrides.
		var acc uint64
		for idx, ov := range snap.PaletteOverrides {
			v := (uint64(idx) << 24) | (uint64(ov.R) << 16) | (uint64(ov.G) << 8) | uint64(ov.B)
			acc ^= v * 0x9e3779b97f4a7c15
		}
		writeU64(acc)
	}
	return h.Sum64()
}

// rowFor returns the compiled cachedRow for visible row y of snap, recompiling
// only when snap.RowGens[y], dimensions, theme, or text system generation changed.
func (c *terminalRenderCache) rowFor(ts *text.System, snap *vt.Snapshot, y int, th *Theme, themeHash uint64) *cachedRow {
	if snap == nil || y < 0 || y >= snap.Rows {
		return nil
	}
	if len(c.rows) < snap.Rows {
		grown := make([]cachedRow, snap.Rows)
		copy(grown, c.rows)
		c.rows = grown
	}
	var tsGen uint64
	if ts != nil {
		tsGen = ts.Generation()
	}
	rowGen := uint64(0)
	if y < len(snap.RowGens) {
		rowGen = snap.RowGens[y]
	}
	cr := &c.rows[y]
	if cr.valid && cr.gen == rowGen && cr.cols == snap.Cols && cr.themeHash == themeHash && cr.tsGen == tsGen {
		return cr
	}

	c.compileRow(cr, ts, snap, y, th, themeHash, rowGen, tsGen)
	return cr
}

func (c *terminalRenderCache) compileRow(cr *cachedRow, ts *text.System, snap *vt.Snapshot, y int, th *Theme, themeHash, rowGen, tsGen uint64) {
	cr.valid = true
	cr.gen = rowGen
	cr.cols = snap.Cols
	cr.themeHash = themeHash
	cr.tsGen = tsGen
	cr.bgRuns = cr.bgRuns[:0]
	cr.textRuns = cr.textRuns[:0]
	cr.boxCells = cr.boxCells[:0]
	cr.decorations = cr.decorations[:0]

	cells := snap.Row(y)
	if len(cells) == 0 {
		return
	}

	baseFont := th.Font
	boldWeight := max(baseFont.Weight, 700)
	if baseFont.Weight >= 700 {
		boldWeight = baseFont.Weight
	}
	styleFor := func(bold, italic bool) text.Style {
		st := baseFont
		if bold {
			st.Weight = boldWeight
		}
		if italic {
			st.Italic = true
		}
		return st
	}

	// Active coalesced text run state (for narrow ASCII cells).
	var (
		hasRun     bool
		runStart   int
		runFg      ui.Color
		runBold    bool
		runItalic  bool
		trailSpace int
	)
	c.sb.Reset()

	flushTextRun := func() {
		if !hasRun {
			return
		}
		raw := c.sb.String()
		if trailSpace > 0 && trailSpace <= len(raw) {
			raw = raw[:len(raw)-trailSpace]
		}
		if raw != "" {
			st := styleFor(runBold, runItalic)
			cr.textRuns = append(cr.textRuns, textRun{
				startCol: runStart,
				text:     raw,
				style:    st,
				fg:       runFg,
				layout:   c.shape(ts, raw, st),
			})
		}
		c.sb.Reset()
		hasRun = false
		trailSpace = 0
	}

	for col := 0; col < len(cells); col++ {
		cell := cells[col]
		if cell.Continuation {
			continue
		}
		cellSpan := max(int(cell.Width), 1)
		if col+cellSpan > len(cells) {
			cellSpan = len(cells) - col
		}

		fg, bg, ul, bgDefault := resolveCellColors(snap, cell.Style, th)

		// 1. Coalesce non-default background runs.
		if !bgDefault {
			if n := len(cr.bgRuns); n > 0 && cr.bgRuns[n-1].endCol == col && cr.bgRuns[n-1].color == bg {
				cr.bgRuns[n-1].endCol = col + cellSpan
			} else {
				cr.bgRuns = append(cr.bgRuns, bgRun{
					startCol: col,
					endCol:   col + cellSpan,
					color:    bg,
				})
			}
		}

		// 2. Coalesce underline and strikethrough decorations.
		strike := cell.Style.Has(vt.AttrStrikethrough)
		if cell.Style.Underline != vt.UnderlineNone || strike {
			if n := len(cr.decorations); n > 0 &&
				cr.decorations[n-1].endCol == col &&
				cr.decorations[n-1].underline == cell.Style.Underline &&
				cr.decorations[n-1].ulColor == ul &&
				cr.decorations[n-1].strike == strike &&
				cr.decorations[n-1].strikeColor == fg {
				cr.decorations[n-1].endCol = col + cellSpan
			} else {
				cr.decorations = append(cr.decorations, decoRun{
					startCol:    col,
					endCol:      col + cellSpan,
					underline:   cell.Style.Underline,
					ulColor:     ul,
					strike:      strike,
					strikeColor: fg,
				})
			}
		}

		// Hidden text needs no glyph drawing (only background & decorations).
		if cell.Style.Has(vt.AttrHidden) {
			flushTextRun()
			continue
		}

		content := cell.Content
		if content == "" || content == " " {
			if hasRun {
				// Keep short internal space runs within a styled run to reduce draw calls.
				if trailSpace < 4 {
					c.sb.WriteByte(' ')
					trailSpace++
				} else {
					flushTextRun()
				}
			}
			continue
		}

		// 3. Geometric vector box-drawing and block elements.
		if cellSpan == 1 {
			if r, sz := utf8.DecodeRuneInString(content); sz == len(content) && isBoxDrawOrBlock(r) {
				flushTextRun()
				cr.boxCells = append(cr.boxCells, boxCell{
					col: col,
					r:   r,
					fg:  fg,
				})
				continue
			}
		}

		bold := cell.Style.Has(vt.AttrBold)
		italic := cell.Style.Has(vt.AttrItalic)

		// 4. Coalesce narrow printable ASCII characters into contiguous runs.
		if cellSpan == 1 && len(content) == 1 && content[0] > 0x20 && content[0] < 0x7f {
			if hasRun && runFg == fg && runBold == bold && runItalic == italic {
				c.sb.WriteByte(content[0])
				trailSpace = 0
				continue
			}
			flushTextRun()
			hasRun = true
			runStart = col
			runFg = fg
			runBold = bold
			runItalic = italic
			trailSpace = 0
			c.sb.WriteByte(content[0])
			continue
		}

		// 5. Wide characters (CJK/emoji) or non-ASCII grapheme clusters are
		// anchored at their exact cell column so grid alignment never drifts.
		flushTextRun()
		st := styleFor(bold, italic)
		cr.textRuns = append(cr.textRuns, textRun{
			startCol: col,
			text:     content,
			style:    st,
			fg:       fg,
			layout:   c.shape(ts, content, st),
		})
	}
	flushTextRun()
}
