// Package view provides headless-first, GPU-accelerated Etch UI components for
// ekesti.dev/etch-terminal: Terminal (single-canvas grid painting with per-row
// dirty caching, style-run coalescing, geometric box-drawing and block-element
// rendering, L1 cursor blink and visual bell flash, keyboard/IME/mouse/scroll
// handling, selection, hyperlinks, search overlay, Limn theme support, and
// accessibility).
package view

import (
	"math"
	"strconv"
	"strings"

	"ekesti.dev/etch-terminal/vt"
	"ekesti.dev/etch/gfx/text"
	"ekesti.dev/etch/ui"
	"ekesti.dev/limn"
	limntheme "ekesti.dev/limn/theme"
)

// Theme defines typography, colors, ANSI 16 palette, and contrast behavior for
// the Terminal view. Any zero ui.Color field falls back to adaptive defaults
// derived from the active Etch appearance (dark or light mode).
type Theme struct {
	Font text.Style

	Background          ui.Color
	Foreground          ui.Color
	Cursor              ui.Color
	CursorText          ui.Color
	SelectionBg         ui.Color
	SelectionFg         ui.Color
	SearchMatchBg       ui.Color
	SearchActiveBg      ui.Color
	Link                ui.Color
	MarkedUnderline     ui.Color
	BellFlash           ui.Color
	ScrollbarTrack      ui.Color
	ScrollbarThumb      ui.Color
	ScrollbarThumbHover ui.Color

	// Overlay chrome defaults (search bar, context menu, exit banner).
	OverlayBg     ui.Color
	OverlayBorder ui.Color
	OverlayFg     ui.Color
	OverlayMuted  ui.Color
	BadgeBg       ui.Color
	BadgeFg       ui.Color
	Error         ui.Color
	Warning       ui.Color
	Success       ui.Color

	// Palette holds the 16 standard ANSI colors (0..7 normal, 8..15 bright).
	Palette [16]ui.Color

	// MinimumContrast enforces a minimum WCAG 2.1 contrast ratio (e.g. 4.5)
	// between non-default/resolved foreground and background colors when > 1.0.
	// Zero disables contrast adjustment.
	MinimumContrast float64

	// BoldIsBright shifts bold ANSI 0..7 foreground colors to bright 8..15.
	BoldIsBright bool
}

// DefaultTheme returns the adaptive dark or light terminal Theme.
func DefaultTheme(dark bool) Theme {
	if dark {
		return DefaultDarkTheme()
	}
	return DefaultLightTheme()
}

// DefaultDarkTheme returns a crisp, high-contrast dark terminal palette.
func DefaultDarkTheme() Theme {
	return Theme{
		Font: text.Style{
			Family:     "monospace",
			Size:       13,
			LineHeight: 1.35,
			TabSize:    8,
		},
		Background:          ui.Hex(0x16181D),
		Foreground:          ui.Hex(0xE2E6EF),
		Cursor:              ui.Hex(0x61AFEF),
		CursorText:          ui.Hex(0x16181D),
		SelectionBg:         ui.RGBA(0.32, 0.56, 0.96, 0.34),
		SearchMatchBg:       ui.RGBA(0.95, 0.75, 0.25, 0.30),
		SearchActiveBg:      ui.RGBA(0.98, 0.58, 0.16, 0.58),
		Link:                ui.Hex(0x61AFEF),
		MarkedUnderline:     ui.Hex(0xE5C07B),
		BellFlash:           ui.RGBA(1, 1, 1, 0.22),
		ScrollbarTrack:      ui.RGBA(1, 1, 1, 0.04),
		ScrollbarThumb:      ui.RGBA(1, 1, 1, 0.22),
		ScrollbarThumbHover: ui.RGBA(1, 1, 1, 0.38),
		OverlayBg:           ui.Hex(0x1E2129),
		OverlayBorder:       ui.RGBA(1, 1, 1, 0.12),
		OverlayFg:           ui.Hex(0xE2E6EF),
		OverlayMuted:        ui.Hex(0x8B95A7),
		BadgeBg:             ui.RGBA(1, 1, 1, 0.10),
		BadgeFg:             ui.Hex(0xC8D0DF),
		Error:               ui.Hex(0xF07178),
		Warning:             ui.Hex(0xE5C07B),
		Success:             ui.Hex(0x98C379),
		Palette: [16]ui.Color{
			ui.Hex(0x1E2127), // 0: black
			ui.Hex(0xE06C75), // 1: red
			ui.Hex(0x98C379), // 2: green
			ui.Hex(0xE5C07B), // 3: yellow
			ui.Hex(0x61AFEF), // 4: blue
			ui.Hex(0xC678DD), // 5: magenta
			ui.Hex(0x56B6C2), // 6: cyan
			ui.Hex(0xABB2BF), // 7: white
			ui.Hex(0x5C6370), // 8: bright black
			ui.Hex(0xF07178), // 9: bright red
			ui.Hex(0xB5E890), // 10: bright green
			ui.Hex(0xF2D398), // 11: bright yellow
			ui.Hex(0x7EC4FF), // 12: bright blue
			ui.Hex(0xD896ED), // 13: bright magenta
			ui.Hex(0x72D2DE), // 14: bright cyan
			ui.Hex(0xE6EDF3), // 15: bright white
		},
	}
}

// DefaultLightTheme returns a clean, legible light terminal palette.
func DefaultLightTheme() Theme {
	return Theme{
		Font: text.Style{
			Family:     "monospace",
			Size:       13,
			LineHeight: 1.35,
			TabSize:    8,
		},
		Background:          ui.Hex(0xFFFFFF),
		Foreground:          ui.Hex(0x1F2328),
		Cursor:              ui.Hex(0x0969DA),
		CursorText:          ui.Hex(0xFFFFFF),
		SelectionBg:         ui.RGBA(0.09, 0.45, 0.90, 0.22),
		SearchMatchBg:       ui.RGBA(0.95, 0.72, 0.10, 0.32),
		SearchActiveBg:      ui.RGBA(0.95, 0.50, 0.10, 0.52),
		Link:                ui.Hex(0x0969DA),
		MarkedUnderline:     ui.Hex(0x9A6700),
		BellFlash:           ui.RGBA(0, 0, 0, 0.14),
		ScrollbarTrack:      ui.RGBA(0, 0, 0, 0.04),
		ScrollbarThumb:      ui.RGBA(0, 0, 0, 0.22),
		ScrollbarThumbHover: ui.RGBA(0, 0, 0, 0.38),
		OverlayBg:           ui.Hex(0xF6F8FA),
		OverlayBorder:       ui.RGBA(0, 0, 0, 0.12),
		OverlayFg:           ui.Hex(0x1F2328),
		OverlayMuted:        ui.Hex(0x57606A),
		BadgeBg:             ui.RGBA(0, 0, 0, 0.08),
		BadgeFg:             ui.Hex(0x24292F),
		Error:               ui.Hex(0xCF222E),
		Warning:             ui.Hex(0x9A6700),
		Success:             ui.Hex(0x1A7F37),
		Palette: [16]ui.Color{
			ui.Hex(0x24292F), // 0: black
			ui.Hex(0xCF222E), // 1: red
			ui.Hex(0x116329), // 2: green
			ui.Hex(0x9A6700), // 3: yellow
			ui.Hex(0x0969DA), // 4: blue
			ui.Hex(0x8250DF), // 5: magenta
			ui.Hex(0x1B7C83), // 6: cyan
			ui.Hex(0x6E7781), // 7: white
			ui.Hex(0x57606A), // 8: bright black
			ui.Hex(0xA40E26), // 9: bright red
			ui.Hex(0x1A7F37), // 10: bright green
			ui.Hex(0xBF8700), // 11: bright yellow
			ui.Hex(0x218BFF), // 12: bright blue
			ui.Hex(0xA475F9), // 13: bright magenta
			ui.Hex(0x3192AA), // 14: bright cyan
			ui.Hex(0x8C959F), // 15: bright white
		},
	}
}

// TokyoNightTheme returns the Tokyo Night dark terminal palette.
func TokyoNightTheme() Theme {
	t := DefaultDarkTheme()
	t.Background = ui.Hex(0x1A1B26)
	t.Foreground = ui.Hex(0xC0CAF5)
	t.Cursor = ui.Hex(0xC0CAF5)
	t.CursorText = ui.Hex(0x1A1B26)
	t.SelectionBg = ui.RGBA(0.20, 0.27, 0.49, 0.55)
	t.Link = ui.Hex(0x7AA2F7)
	t.OverlayBg = ui.Hex(0x24283B)
	t.OverlayFg = ui.Hex(0xC0CAF5)
	t.Palette = [16]ui.Color{
		ui.Hex(0x15161E), ui.Hex(0xF7768E), ui.Hex(0x9ECE6A), ui.Hex(0xE0AF68),
		ui.Hex(0x7AA2F7), ui.Hex(0xBB9AF7), ui.Hex(0x7DCFFF), ui.Hex(0xA9B1D6),
		ui.Hex(0x414868), ui.Hex(0xF7768E), ui.Hex(0x9ECE6A), ui.Hex(0xE0AF68),
		ui.Hex(0x7AA2F7), ui.Hex(0xBB9AF7), ui.Hex(0x7DCFFF), ui.Hex(0xC0CAF5),
	}
	return t
}

// CatppuccinMochaTheme returns the Catppuccin Mocha dark terminal palette.
func CatppuccinMochaTheme() Theme {
	t := DefaultDarkTheme()
	t.Background = ui.Hex(0x1E1E2E)
	t.Foreground = ui.Hex(0xCDD6F4)
	t.Cursor = ui.Hex(0xF5E0DC)
	t.CursorText = ui.Hex(0x1E1E2E)
	t.SelectionBg = ui.RGBA(0.35, 0.36, 0.44, 0.55)
	t.Link = ui.Hex(0x89B4FA)
	t.OverlayBg = ui.Hex(0x313244)
	t.OverlayFg = ui.Hex(0xCDD6F4)
	t.Palette = [16]ui.Color{
		ui.Hex(0x45475A), ui.Hex(0xF38BA8), ui.Hex(0xA6E3A1), ui.Hex(0xF9E2AF),
		ui.Hex(0x89B4FA), ui.Hex(0xF5C2E7), ui.Hex(0x94E2D5), ui.Hex(0xBAC2DE),
		ui.Hex(0x585B70), ui.Hex(0xF38BA8), ui.Hex(0xA6E3A1), ui.Hex(0xF9E2AF),
		ui.Hex(0x89B4FA), ui.Hex(0xF5C2E7), ui.Hex(0x94E2D5), ui.Hex(0xA6ADC8),
	}
	return t
}

// DraculaTheme returns the Dracula dark terminal palette.
func DraculaTheme() Theme {
	t := DefaultDarkTheme()
	t.Background = ui.Hex(0x282A36)
	t.Foreground = ui.Hex(0xF8F8F2)
	t.Cursor = ui.Hex(0xF8F8F2)
	t.CursorText = ui.Hex(0x282A36)
	t.SelectionBg = ui.RGBA(0.27, 0.28, 0.35, 0.72)
	t.Link = ui.Hex(0x8BE9FD)
	t.OverlayBg = ui.Hex(0x343746)
	t.OverlayFg = ui.Hex(0xF8F8F2)
	t.Palette = [16]ui.Color{
		ui.Hex(0x21222C), ui.Hex(0xFF5555), ui.Hex(0x50FA7B), ui.Hex(0xF1FA8C),
		ui.Hex(0xBD93F9), ui.Hex(0xFF79C6), ui.Hex(0x8BE9FD), ui.Hex(0xF8F8F2),
		ui.Hex(0x6272A4), ui.Hex(0xFF6E6E), ui.Hex(0x69FF94), ui.Hex(0xFFFFA5),
		ui.Hex(0xD6ACFF), ui.Hex(0xFF92DF), ui.Hex(0xA4FFFF), ui.Hex(0xFFFFFF),
	}
	return t
}

// SolarizedDarkTheme returns the Solarized Dark terminal palette.
func SolarizedDarkTheme() Theme {
	t := DefaultDarkTheme()
	t.Background = ui.Hex(0x002B36)
	t.Foreground = ui.Hex(0x839496)
	t.Cursor = ui.Hex(0x93A1A1)
	t.CursorText = ui.Hex(0x002B36)
	t.SelectionBg = ui.RGBA(0.03, 0.21, 0.26, 0.85)
	t.Link = ui.Hex(0x268BD2)
	t.OverlayBg = ui.Hex(0x073642)
	t.OverlayFg = ui.Hex(0x93A1A1)
	t.Palette = [16]ui.Color{
		ui.Hex(0x073642), ui.Hex(0xDC322F), ui.Hex(0x859900), ui.Hex(0xB58900),
		ui.Hex(0x268BD2), ui.Hex(0xD33682), ui.Hex(0x2AA198), ui.Hex(0xEEE8D5),
		ui.Hex(0x002B36), ui.Hex(0xCB4B16), ui.Hex(0x586E75), ui.Hex(0x657B83),
		ui.Hex(0x839496), ui.Hex(0x6C71C4), ui.Hex(0x93A1A1), ui.Hex(0xFDF6E3),
	}
	return t
}

// SolarizedLightTheme returns the Solarized Light terminal palette.
func SolarizedLightTheme() Theme {
	t := DefaultLightTheme()
	t.Background = ui.Hex(0xFDF6E3)
	t.Foreground = ui.Hex(0x657B83)
	t.Cursor = ui.Hex(0x586E75)
	t.CursorText = ui.Hex(0xFDF6E3)
	t.SelectionBg = ui.RGBA(0.93, 0.91, 0.84, 0.85)
	t.Link = ui.Hex(0x268BD2)
	t.OverlayBg = ui.Hex(0xEEE8D5)
	t.OverlayFg = ui.Hex(0x586E75)
	t.Palette = [16]ui.Color{
		ui.Hex(0x073642), ui.Hex(0xDC322F), ui.Hex(0x859900), ui.Hex(0xB58900),
		ui.Hex(0x268BD2), ui.Hex(0xD33682), ui.Hex(0x2AA198), ui.Hex(0xEEE8D5),
		ui.Hex(0x002B36), ui.Hex(0xCB4B16), ui.Hex(0x586E75), ui.Hex(0x657B83),
		ui.Hex(0x839496), ui.Hex(0x6C71C4), ui.Hex(0x93A1A1), ui.Hex(0xFDF6E3),
	}
	return t
}

// ThemeFromLimn converts any ekesti.dev/limn/theme.Theme (such as TokyoNight,
// CatppuccinMocha, GithubDark, GithubLight, Dracula, OneDark, Vesper) into a
// complete Terminal Theme with matching ANSI 16 palette colors.
func ThemeFromLimn(lt limntheme.Theme) Theme {
	isLight := lt.Scheme == limntheme.SchemeLight
	base := DefaultDarkTheme()
	if isLight {
		base = DefaultLightTheme()
	}

	if c, ok := parseHexColor(lt.Bg); ok {
		base.Background = c
		base.CursorText = c
		if isLight {
			base.OverlayBg = adjustBrightness(c, 0.95)
		} else {
			base.OverlayBg = adjustBrightness(c, 1.18)
		}
	}
	if c, ok := parseHexColor(lt.Fg); ok {
		base.Foreground = c
		base.OverlayFg = c
		base.Palette[7] = c
		base.Palette[15] = brightenColor(c, isLight)
	}
	if c, ok := parseHexColor(lt.Numbers); ok {
		base.OverlayMuted = c
		base.Palette[8] = c
	}

	// Map Limn semantic syntax tokens onto ANSI 16 slots.
	tok := func(k limn.TokenKind) (ui.Color, bool) {
		if int(k) >= len(lt.Tokens) {
			return ui.Color{}, false
		}
		return parseHexColor(lt.Tokens[k])
	}
	if c, ok := tok(limn.Comment); ok {
		base.Palette[8] = c
		base.OverlayMuted = c
	}
	if c, ok := tok(limn.Error); ok {
		base.Palette[1] = c
		base.Palette[9] = brightenColor(c, isLight)
		base.Error = c
	} else if c, ok := tok(limn.Deleted); ok {
		base.Palette[1] = c
		base.Palette[9] = brightenColor(c, isLight)
		base.Error = c
	}
	if c, ok := tok(limn.String); ok {
		base.Palette[2] = c
		base.Palette[10] = brightenColor(c, isLight)
		base.Success = c
	} else if c, ok := tok(limn.Inserted); ok {
		base.Palette[2] = c
		base.Palette[10] = brightenColor(c, isLight)
		base.Success = c
	}
	if c, ok := tok(limn.Type); ok {
		base.Palette[3] = c
		base.Palette[11] = brightenColor(c, isLight)
		base.Warning = c
		base.MarkedUnderline = c
	} else if c, ok := tok(limn.Constant); ok {
		base.Palette[3] = c
		base.Palette[11] = brightenColor(c, isLight)
		base.Warning = c
	}
	if c, ok := tok(limn.Func); ok {
		base.Palette[4] = c
		base.Palette[12] = brightenColor(c, isLight)
		base.Cursor = c
		base.Link = c
	}
	if c, ok := tok(limn.Keyword); ok {
		base.Palette[5] = c
		base.Palette[13] = brightenColor(c, isLight)
	}
	if c, ok := tok(limn.Operator); ok {
		base.Palette[6] = c
		base.Palette[14] = brightenColor(c, isLight)
	} else if c, ok := tok(limn.Escape); ok {
		base.Palette[6] = c
		base.Palette[14] = brightenColor(c, isLight)
	}
	return base
}

func resolveTheme(override Theme, dark bool) Theme {
	base := DefaultTheme(dark)
	if override.Font.Family != "" {
		base.Font.Family = override.Font.Family
	}
	if override.Font.Size > 0 {
		base.Font.Size = override.Font.Size
	}
	if override.Font.Weight > 0 {
		base.Font.Weight = override.Font.Weight
	}
	if override.Font.Italic {
		base.Font.Italic = true
	}
	if override.Font.LineHeight > 0 {
		base.Font.LineHeight = override.Font.LineHeight
	}
	if override.Font.LetterSpacing != 0 {
		base.Font.LetterSpacing = override.Font.LetterSpacing
	}
	if override.Font.Features != "" {
		base.Font.Features = override.Font.Features
	}
	if override.Font.TabSize > 0 {
		base.Font.TabSize = override.Font.TabSize
	}

	pick := func(dst *ui.Color, src ui.Color) {
		if !src.IsZero() {
			*dst = src
		}
	}
	pick(&base.Background, override.Background)
	pick(&base.Foreground, override.Foreground)
	pick(&base.Cursor, override.Cursor)
	pick(&base.CursorText, override.CursorText)
	pick(&base.SelectionBg, override.SelectionBg)
	pick(&base.SelectionFg, override.SelectionFg)
	pick(&base.SearchMatchBg, override.SearchMatchBg)
	pick(&base.SearchActiveBg, override.SearchActiveBg)
	pick(&base.Link, override.Link)
	pick(&base.MarkedUnderline, override.MarkedUnderline)
	pick(&base.BellFlash, override.BellFlash)
	pick(&base.ScrollbarTrack, override.ScrollbarTrack)
	pick(&base.ScrollbarThumb, override.ScrollbarThumb)
	pick(&base.ScrollbarThumbHover, override.ScrollbarThumbHover)
	pick(&base.OverlayBg, override.OverlayBg)
	pick(&base.OverlayBorder, override.OverlayBorder)
	pick(&base.OverlayFg, override.OverlayFg)
	pick(&base.OverlayMuted, override.OverlayMuted)
	pick(&base.BadgeBg, override.BadgeBg)
	pick(&base.BadgeFg, override.BadgeFg)
	pick(&base.Error, override.Error)
	pick(&base.Warning, override.Warning)
	pick(&base.Success, override.Success)

	for i := range base.Palette {
		if !override.Palette[i].IsZero() {
			base.Palette[i] = override.Palette[i]
		}
	}
	if override.MinimumContrast > 0 {
		base.MinimumContrast = override.MinimumContrast
	}
	if override.BoldIsBright {
		base.BoldIsBright = true
	}
	return base
}

func parseHexColor(s string) (ui.Color, bool) {
	s = strings.TrimSpace(strings.TrimPrefix(s, "#"))
	if len(s) == 3 {
		s = string([]byte{s[0], s[0], s[1], s[1], s[2], s[2]})
	}
	switch len(s) {
	case 6:
		v, err := strconv.ParseUint(s, 16, 32)
		if err != nil {
			return ui.Color{}, false
		}
		return ui.Hex(uint32(v)), true
	case 8:
		v, err := strconv.ParseUint(s, 16, 32)
		if err != nil {
			return ui.Color{}, false
		}
		r := float32((v>>24)&0xFF) / 255.0
		g := float32((v>>16)&0xFF) / 255.0
		b := float32((v>>8)&0xFF) / 255.0
		a := float32(v&0xFF) / 255.0
		return ui.RGBA(r, g, b, a), true
	default:
		return ui.Color{}, false
	}
}

func adjustBrightness(c ui.Color, factor float32) ui.Color {
	r, g, b, a := c.RGBA()
	return ui.RGBA(clamp01f(r*factor), clamp01f(g*factor), clamp01f(b*factor), a)
}

func brightenColor(c ui.Color, isLight bool) ui.Color {
	if isLight {
		return adjustBrightness(c, 0.85)
	}
	r, g, b, a := c.RGBA()
	return ui.RGBA(
		clamp01f(r+(1-r)*0.18),
		clamp01f(g+(1-g)*0.18),
		clamp01f(b+(1-b)*0.18),
		a,
	)
}

func clamp01f(v float32) float32 {
	if v < 0 {
		return 0
	}
	if v > 1 {
		return 1
	}
	return v
}

func vtColorToUI(c vt.Color, fallback ui.Color, palette *[16]ui.Color, overrides map[uint8]vt.Color) ui.Color {
	switch c.Kind {
	case vt.ColorDefault:
		return fallback
	case vt.ColorIndexed:
		if overrides != nil {
			if ov, ok := overrides[c.Index]; ok && ov.Kind == vt.ColorRGB {
				return ui.RGBA(float32(ov.R)/255.0, float32(ov.G)/255.0, float32(ov.B)/255.0, 1)
			}
		}
		if c.Index < 16 {
			return palette[c.Index]
		}
		r, g, b := vt.ANSI256RGB(c.Index)
		return ui.RGBA(float32(r)/255.0, float32(g)/255.0, float32(b)/255.0, 1)
	case vt.ColorRGB:
		return ui.RGBA(float32(c.R)/255.0, float32(c.G)/255.0, float32(c.B)/255.0, 1)
	default:
		return fallback
	}
}

func uiColorToVT(c ui.Color) vt.Color {
	if c.IsZero() {
		return vt.DefaultColor()
	}
	r, g, b, _ := c.RGBA()
	return vt.RGBColor(
		uint8(math.Round(float64(clamp01f(r)*255))),
		uint8(math.Round(float64(clamp01f(g)*255))),
		uint8(math.Round(float64(clamp01f(b)*255))),
	)
}

func resolvedDefaultColors(snap *vt.Snapshot, th *Theme) (fg, bg, cursor ui.Color) {
	fg = th.Foreground
	bg = th.Background
	cursor = th.Cursor
	if snap == nil {
		return fg, bg, cursor
	}
	if !snap.DefaultFg.IsDefault() {
		fg = vtColorToUI(snap.DefaultFg, fg, &th.Palette, snap.PaletteOverrides)
	}
	if !snap.DefaultBg.IsDefault() {
		bg = vtColorToUI(snap.DefaultBg, bg, &th.Palette, snap.PaletteOverrides)
	}
	if !snap.DefaultCursor.IsDefault() {
		cursor = vtColorToUI(snap.DefaultCursor, cursor, &th.Palette, snap.PaletteOverrides)
	}
	return fg, bg, cursor
}

// resolveCellColors computes the final foreground, background, and underline
// colors for a terminal cell, applying OSC 4/10/11 overrides, BoldIsBright,
// Inverse, Faint/Dim, Hidden/Conceal, and optional WCAG MinimumContrast.
func resolveCellColors(snap *vt.Snapshot, style vt.Style, th *Theme) (fg, bg, ul ui.Color, bgIsDefault bool) {
	defFg, defBg, _ := resolvedDefaultColors(snap, th)
	var overrides map[uint8]vt.Color
	if snap != nil {
		overrides = snap.PaletteOverrides
	}

	fgColor := style.Fg
	if th.BoldIsBright && style.Has(vt.AttrBold) && fgColor.Kind == vt.ColorIndexed && fgColor.Index < 8 {
		fgColor.Index += 8
	}

	fg = vtColorToUI(fgColor, defFg, &th.Palette, overrides)
	bg = vtColorToUI(style.Bg, defBg, &th.Palette, overrides)
	bgIsDefault = style.Bg.IsDefault()

	if style.Has(vt.AttrInverse) {
		fg, bg = bg, fg
		bgIsDefault = false
	}

	if style.Has(vt.AttrHidden) {
		fg = bg
	} else {
		if style.Has(vt.AttrFaint) {
			fr, fgG, fb, fa := fg.RGBA()
			br, bgG, bb, _ := bg.RGBA()
			fg = ui.RGBA(
				br+(fr-br)*0.55,
				bgG+(fgG-bgG)*0.55,
				bb+(fb-bb)*0.55,
				fa,
			)
		}
		if th.MinimumContrast > 1.0 {
			fg = enforceMinimumContrast(fg, bg, th.MinimumContrast)
		}
	}

	if style.Underline != vt.UnderlineNone {
		if style.UnderlineColor.IsDefault() {
			ul = fg
		} else {
			ul = vtColorToUI(style.UnderlineColor, fg, &th.Palette, overrides)
		}
	}
	return fg, bg, ul, bgIsDefault
}

// enforceMinimumContrast adjusts fg toward white or black until its WCAG 2.1
// contrast ratio against bg meets minRatio (capped at what is achievable).
func enforceMinimumContrast(fg, bg ui.Color, minRatio float64) ui.Color {
	if minRatio <= 1.0 {
		return fg
	}
	if minRatio > 21.0 {
		minRatio = 21.0
	}
	lBg := relativeLuminance(bg)
	lFg := relativeLuminance(fg)
	if contrastRatio(lFg, lBg) >= minRatio {
		return fg
	}

	// Pick direction (lighter vs darker) that can reach higher contrast.
	whiteRatio := contrastRatio(1.0, lBg)
	blackRatio := contrastRatio(0.0, lBg)
	towardWhite := whiteRatio >= blackRatio
	if towardWhite && whiteRatio < minRatio && blackRatio > whiteRatio {
		towardWhite = false
	}

	fr, fgG, fb, fa := fg.RGBA()
	var tr, tg, tb float32
	if towardWhite {
		tr, tg, tb = 1, 1, 1
	}

	lo, hi := float32(0), float32(1)
	best := ui.RGBA(tr, tg, tb, fa)
	for range 8 {
		mid := (lo + hi) * 0.5
		cand := ui.RGBA(
			fr+(tr-fr)*mid,
			fgG+(tg-fgG)*mid,
			fb+(tb-fb)*mid,
			fa,
		)
		if contrastRatio(relativeLuminance(cand), lBg) >= minRatio {
			best = cand
			hi = mid
		} else {
			lo = mid
		}
	}
	return best
}

func relativeLuminance(c ui.Color) float64 {
	r, g, b, _ := c.RGBA()
	return 0.2126*srgbToLinear(float64(r)) + 0.7152*srgbToLinear(float64(g)) + 0.0722*srgbToLinear(float64(b))
}

func srgbToLinear(v float64) float64 {
	if v <= 0.04045 {
		return v / 12.92
	}
	return math.Pow((v+0.055)/1.055, 2.4)
}

func contrastRatio(l1, l2 float64) float64 {
	if l1 < l2 {
		l1, l2 = l2, l1
	}
	return (l1 + 0.05) / (l2 + 0.05)
}
