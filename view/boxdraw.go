package view

import (
	"math"

	"ekesti.dev/etch-terminal/vt"
	"ekesti.dev/etch/gfx/geom"
	"ekesti.dev/etch/ui"
)

// isBoxDrawOrBlock reports whether r lies in Unicode Box Drawing (U+2500..U+257F)
// or Block Elements (U+2580..U+259F) and should be rendered geometrically for
// seamless, DPR-crisp lines and blocks.
func isBoxDrawOrBlock(r rune) bool {
	return (r >= 0x2500 && r <= 0x257F) || (r >= 0x2580 && r <= 0x259F)
}

func snapDPR(v, scale float32) float32 {
	if scale <= 0 {
		scale = 1
	}
	return float32(math.Round(float64(v*scale))) / scale
}

// paintBoxDrawOrBlock renders Unicode Box Drawing (U+2500..U+257F) and Block
// Elements (U+2580..U+259F) as crisp DPR-aligned GPU primitives.
func paintBoxDrawOrBlock(cv *ui.Canvas, r rune, x, y, w, h float32, col ui.Color) bool {
	if r >= 0x2580 && r <= 0x259F {
		return paintBlockElement(cv, r, x, y, w, h, col)
	}
	if r >= 0x2500 && r <= 0x257F {
		return paintBoxDrawing(cv, r, x, y, w, h, col)
	}
	return false
}

func paintBlockElement(cv *ui.Canvas, r rune, x, y, w, h float32, col ui.Color) bool {
	fill := func(rx, ry, rw, rh float32, c ui.Color) {
		if rw <= 0 || rh <= 0 {
			return
		}
		cv.FillRect(geom.RectF{X: float64(rx), Y: float64(ry), W: float64(rw), H: float64(rh)}, c)
	}
	hw := w * 0.5
	hh := h * 0.5
	switch r {
	case 0x2580: // ▀ upper half
		fill(x, y, w, hh, col)
	case 0x2581, 0x2582, 0x2583, 0x2584, 0x2585, 0x2586, 0x2587: // ▁..▇ lower 1/8..7/8
		frac := float32(r-0x2580) / 8.0
		bh := h * frac
		fill(x, y+h-bh, w, bh, col)
	case 0x2588: // █ full block
		fill(x, y, w, h, col)
	case 0x2589, 0x258A, 0x258B, 0x258C, 0x258D, 0x258E, 0x258F: // ▉..▏ left 7/8..1/8
		frac := float32(0x2590-r) / 8.0
		fill(x, y, w*frac, h, col)
	case 0x2590: // ▐ right half
		fill(x+hw, y, w-hw, h, col)
	case 0x2591: // ░ light shade
		fill(x, y, w, h, col.WithAlpha(0.25))
	case 0x2592: // ▒ medium shade
		fill(x, y, w, h, col.WithAlpha(0.50))
	case 0x2593: // ▓ dark shade
		fill(x, y, w, h, col.WithAlpha(0.75))
	case 0x2594: // ▔ upper 1/8
		fill(x, y, w, h/8.0, col)
	case 0x2595: // ▕ right 1/8
		bw := w / 8.0
		fill(x+w-bw, y, bw, h, col)
	case 0x2596: // ▖ quadrant lower left
		fill(x, y+hh, hw, h-hh, col)
	case 0x2597: // ▗ quadrant lower right
		fill(x+hw, y+hh, w-hw, h-hh, col)
	case 0x2598: // ▘ quadrant upper left
		fill(x, y, hw, hh, col)
	case 0x2599: // ▙ quadrant upper left + lower left + lower right
		fill(x, y, hw, h, col)
		fill(x+hw, y+hh, w-hw, h-hh, col)
	case 0x259A: // ▚ quadrant upper left + lower right
		fill(x, y, hw, hh, col)
		fill(x+hw, y+hh, w-hw, h-hh, col)
	case 0x259B: // ▛ quadrant upper left + upper right + lower left
		fill(x, y, w, hh, col)
		fill(x, y+hh, hw, h-hh, col)
	case 0x259C: // ▜ quadrant upper left + upper right + lower right
		fill(x, y, w, hh, col)
		fill(x+hw, y+hh, w-hw, h-hh, col)
	case 0x259D: // ▝ quadrant upper right
		fill(x+hw, y, w-hw, hh, col)
	case 0x259E: // ▞ quadrant upper right + lower left
		fill(x+hw, y, w-hw, hh, col)
		fill(x, y+hh, hw, h-hh, col)
	case 0x259F: // ▟ quadrant upper right + lower left + lower right
		fill(x+hw, y, w-hw, h, col)
		fill(x, y+hh, hw, h-hh, col)
	default:
		return false
	}
	return true
}

// lineKind encodes an arm weight: 0=none, 1=light, 2=heavy, 3=double.
type armKind uint8

const (
	armNone armKind = iota
	armLight
	armHeavy
	armDouble
)

type boxArms struct {
	l, r, u, d armKind
}

func paintBoxDrawing(cv *ui.Canvas, r rune, x, y, w, h float32, col ui.Color) bool {
	scale := cv.Scale()
	light := max(snapDPR(max(h*0.075, 1.0), scale), 1.0/max(scale, 1))
	heavy := max(snapDPR(light*2.0, scale), light+1.0/max(scale, 1))
	cx := snapDPR(x+w*0.5, scale)
	cy := snapDPR(y+h*0.5, scale)

	// Special diagonals.
	switch r {
	case 0x2571: // ╱
		cv.Line([2]float32{x + w, y}, [2]float32{x, y + h}, light, col)
		return true
	case 0x2572: // ╲
		cv.Line([2]float32{x, y}, [2]float32{x + w, y + h}, light, col)
		return true
	case 0x2573: // ╳
		cv.Line([2]float32{x + w, y}, [2]float32{x, y + h}, light, col)
		cv.Line([2]float32{x, y}, [2]float32{x + w, y + h}, light, col)
		return true
	}

	// Dashed horizontal / vertical lines.
	switch r {
	case 0x2504, 0x2505, 0x2508, 0x2509, 0x254C, 0x254D:
		t := light
		if r == 0x2505 || r == 0x2509 || r == 0x254D {
			t = heavy
		}
		segs := 3
		if r == 0x2508 || r == 0x2509 {
			segs = 4
		} else if r == 0x254C || r == 0x254D {
			segs = 2
		}
		step := w / float32(segs)
		dash := step * 0.6
		for i := range segs {
			sx := x + float32(i)*step
			cv.FillRect(geom.RectF{X: float64(sx), Y: float64(cy - t*0.5), W: float64(dash), H: float64(t)}, col)
		}
		return true
	case 0x2506, 0x2507, 0x250A, 0x250B, 0x254E, 0x254F:
		t := light
		if r == 0x2507 || r == 0x250B || r == 0x254F {
			t = heavy
		}
		segs := 3
		if r == 0x250A || r == 0x250B {
			segs = 4
		} else if r == 0x254E || r == 0x254F {
			segs = 2
		}
		step := h / float32(segs)
		dash := step * 0.6
		for i := range segs {
			sy := y + float32(i)*step
			cv.FillRect(geom.RectF{X: float64(cx - t*0.5), Y: float64(sy), W: float64(t), H: float64(dash)}, col)
		}
		return true
	}

	// Rounded corners (╭ ╮ ╯ ╰).
	switch r {
	case 0x256D: // ╭ down + right
		paintRoundedCorner(cv, cx, cy, x+w, y+h, light, col, true, true)
		return true
	case 0x256E: // ╮ down + left
		paintRoundedCorner(cv, cx, cy, x, y+h, light, col, false, true)
		return true
	case 0x256F: // ╯ up + left
		paintRoundedCorner(cv, cx, cy, x, y, light, col, false, false)
		return true
	case 0x2570: // ╰ up + right
		paintRoundedCorner(cv, cx, cy, x+w, y, light, col, true, false)
		return true
	}

	arms, ok := lookupBoxArms(r)
	if !ok {
		return false
	}

	gap := max(snapDPR(light*1.5, scale), light+1.0/max(scale, 1))
	thick := func(k armKind) float32 {
		if k == armHeavy {
			return heavy
		}
		return light
	}

	// Draw horizontal arms.
	hHalfMax := max(thick(arms.u), thick(arms.d)) * 0.5
	if arms.u == armDouble || arms.d == armDouble {
		hHalfMax = gap + light*0.5
	}
	vHalfMax := max(thick(arms.l), thick(arms.r)) * 0.5
	if arms.l == armDouble || arms.r == armDouble {
		vHalfMax = gap + light*0.5
	}

	drawH := func(x0, x1 float32, k armKind) {
		if k == armNone || x1 <= x0 {
			return
		}
		if k == armDouble {
			cv.FillRect(geom.RectF{X: float64(x0), Y: float64(cy - gap - light*0.5), W: float64(x1 - x0), H: float64(light)}, col)
			cv.FillRect(geom.RectF{X: float64(x0), Y: float64(cy + gap - light*0.5), W: float64(x1 - x0), H: float64(light)}, col)
			return
		}
		t := thick(k)
		cv.FillRect(geom.RectF{X: float64(x0), Y: float64(cy - t*0.5), W: float64(x1 - x0), H: float64(t)}, col)
	}
	drawV := func(y0, y1 float32, k armKind) {
		if k == armNone || y1 <= y0 {
			return
		}
		if k == armDouble {
			cv.FillRect(geom.RectF{X: float64(cx - gap - light*0.5), Y: float64(y0), W: float64(light), H: float64(y1 - y0)}, col)
			cv.FillRect(geom.RectF{X: float64(cx + gap - light*0.5), Y: float64(y0), W: float64(light), H: float64(y1 - y0)}, col)
			return
		}
		t := thick(k)
		cv.FillRect(geom.RectF{X: float64(cx - t*0.5), Y: float64(y0), W: float64(t), H: float64(y1 - y0)}, col)
	}

	if arms.l != armNone && arms.l == arms.r {
		drawH(x, x+w, arms.l)
	} else {
		if arms.l != armNone {
			endX := cx + hHalfMax
			if arms.r == armNone && arms.u == armNone && arms.d == armNone {
				endX = cx
			}
			drawH(x, endX, arms.l)
		}
		if arms.r != armNone {
			startX := cx - hHalfMax
			if arms.l == armNone && arms.u == armNone && arms.d == armNone {
				startX = cx
			}
			drawH(startX, x+w, arms.r)
		}
	}

	if arms.u != armNone && arms.u == arms.d {
		drawV(y, y+h, arms.u)
	} else {
		if arms.u != armNone {
			endY := cy + vHalfMax
			if arms.d == armNone && arms.l == armNone && arms.r == armNone {
				endY = cy
			}
			drawV(y, endY, arms.u)
		}
		if arms.d != armNone {
			startY := cy - vHalfMax
			if arms.u == armNone && arms.l == armNone && arms.r == armNone {
				startY = cy
			}
			drawV(startY, y+h, arms.d)
		}
	}
	return true
}

func paintRoundedCorner(cv *ui.Canvas, cx, cy, edgeX, edgeY, thick float32, col ui.Color, goRight, goDown bool) {
	rx := float32(math.Abs(float64(edgeX - cx)))
	ry := float32(math.Abs(float64(edgeY - cy)))
	rad := min(rx, ry) * 0.75
	sx := float32(1)
	if !goRight {
		sx = -1
	}
	sy := float32(1)
	if !goDown {
		sy = -1
	}
	// Horizontal straight segment from bend to horizontal edge.
	hx0 := cx + sx*rad
	hx1 := edgeX
	if hx0 > hx1 {
		hx0, hx1 = hx1, hx0
	}
	if hx1 > hx0 {
		cv.FillRect(geom.RectF{X: float64(hx0), Y: float64(cy - thick*0.5), W: float64(hx1 - hx0), H: float64(thick)}, col)
	}
	// Vertical straight segment from bend to vertical edge.
	vy0 := cy + sy*rad
	vy1 := edgeY
	if vy0 > vy1 {
		vy0, vy1 = vy1, vy0
	}
	if vy1 > vy0 {
		cv.FillRect(geom.RectF{X: float64(cx - thick*0.5), Y: float64(vy0), W: float64(thick), H: float64(vy1 - vy0)}, col)
	}
	// Quarter-circle arc approximated cleanly with 4 line segments.
	arcCX := cx + sx*rad
	arcCY := cy + sy*rad
	const steps = 4
	prev := [2]float32{cx, cy + sy*rad}
	for i := 1; i <= steps; i++ {
		t := float64(i) / float64(steps) * (math.Pi * 0.5)
		px := arcCX - sx*rad*float32(math.Cos(t))
		py := arcCY - sy*rad*float32(math.Sin(t))
		cur := [2]float32{px, py}
		cv.Line(prev, cur, thick, col)
		prev = cur
	}
}

func lookupBoxArms(r rune) (boxArms, bool) {
	const (
		N = armNone
		L = armLight
		H = armHeavy
		D = armDouble
	)
	switch r {
	case 0x2500: // ─
		return boxArms{L, L, N, N}, true
	case 0x2501: // ━
		return boxArms{H, H, N, N}, true
	case 0x2502: // │
		return boxArms{N, N, L, L}, true
	case 0x2503: // ┃
		return boxArms{N, N, H, H}, true
	case 0x250C: // ┌
		return boxArms{N, L, N, L}, true
	case 0x250D: // ┍
		return boxArms{N, H, N, L}, true
	case 0x250E: // ┎
		return boxArms{N, L, N, H}, true
	case 0x250F: // ┏
		return boxArms{N, H, N, H}, true
	case 0x2510: // ┐
		return boxArms{L, N, N, L}, true
	case 0x2511: // ┑
		return boxArms{H, N, N, L}, true
	case 0x2512: // ┒
		return boxArms{L, N, N, H}, true
	case 0x2513: // ┓
		return boxArms{H, N, N, H}, true
	case 0x2514: // └
		return boxArms{N, L, L, N}, true
	case 0x2515: // ┕
		return boxArms{N, H, L, N}, true
	case 0x2516: // ┖
		return boxArms{N, L, H, N}, true
	case 0x2517: // ┗
		return boxArms{N, H, H, N}, true
	case 0x2518: // ┘
		return boxArms{L, N, L, N}, true
	case 0x2519: // ┙
		return boxArms{H, N, L, N}, true
	case 0x251A: // ┚
		return boxArms{L, N, H, N}, true
	case 0x251B: // ┛
		return boxArms{H, N, H, N}, true
	case 0x251C: // ├
		return boxArms{N, L, L, L}, true
	case 0x251D: // ┝
		return boxArms{N, H, L, L}, true
	case 0x251E: // ┞
		return boxArms{N, L, H, L}, true
	case 0x251F: // ┟
		return boxArms{N, L, L, H}, true
	case 0x2520: // ┠
		return boxArms{N, L, H, H}, true
	case 0x2521: // ┡
		return boxArms{N, H, H, L}, true
	case 0x2522: // ┢
		return boxArms{N, H, L, H}, true
	case 0x2523: // ┣
		return boxArms{N, H, H, H}, true
	case 0x2524: // ┤
		return boxArms{L, N, L, L}, true
	case 0x2525: // ┥
		return boxArms{H, N, L, L}, true
	case 0x2526: // ┦
		return boxArms{L, N, H, L}, true
	case 0x2527: // ┧
		return boxArms{L, N, L, H}, true
	case 0x2528: // ┨
		return boxArms{L, N, H, H}, true
	case 0x2529: // ┩
		return boxArms{H, N, H, L}, true
	case 0x252A: // ┪
		return boxArms{H, N, L, H}, true
	case 0x252B: // ┫
		return boxArms{H, N, H, H}, true
	case 0x252C: // ┬
		return boxArms{L, L, N, L}, true
	case 0x252D: // ┭
		return boxArms{H, L, N, L}, true
	case 0x252E: // ┮
		return boxArms{L, H, N, L}, true
	case 0x252F: // ┯
		return boxArms{H, H, N, L}, true
	case 0x2530: // ┰
		return boxArms{L, L, N, H}, true
	case 0x2531: // ┱
		return boxArms{H, L, N, H}, true
	case 0x2532: // ┲
		return boxArms{L, H, N, H}, true
	case 0x2533: // ┳
		return boxArms{H, H, N, H}, true
	case 0x2534: // ┴
		return boxArms{L, L, L, N}, true
	case 0x2535: // ┵
		return boxArms{H, L, L, N}, true
	case 0x2536: // ┶
		return boxArms{L, H, L, N}, true
	case 0x2537: // ┷
		return boxArms{H, H, L, N}, true
	case 0x2538: // ┸
		return boxArms{L, L, H, N}, true
	case 0x2539: // ┹
		return boxArms{H, L, H, N}, true
	case 0x253A: // ┺
		return boxArms{L, H, H, N}, true
	case 0x253B: // ┻
		return boxArms{H, H, H, N}, true
	case 0x253C: // ┼
		return boxArms{L, L, L, L}, true
	case 0x253D: // ┽
		return boxArms{H, L, L, L}, true
	case 0x253E: // ┾
		return boxArms{L, H, L, L}, true
	case 0x253F: // ┿
		return boxArms{H, H, L, L}, true
	case 0x2540: // ╀
		return boxArms{L, L, H, L}, true
	case 0x2541: // ╁
		return boxArms{L, L, L, H}, true
	case 0x2542: // ╂
		return boxArms{L, L, H, H}, true
	case 0x2543: // ╃
		return boxArms{H, L, H, L}, true
	case 0x2544: // ╄
		return boxArms{L, H, H, L}, true
	case 0x2545: // ╅
		return boxArms{H, L, L, H}, true
	case 0x2546: // ╆
		return boxArms{L, H, L, H}, true
	case 0x2547: // ╇
		return boxArms{H, H, H, L}, true
	case 0x2548: // ╈
		return boxArms{H, H, L, H}, true
	case 0x2549: // ╉
		return boxArms{H, L, H, H}, true
	case 0x254A: // ╊
		return boxArms{L, H, H, H}, true
	case 0x254B: // ╋
		return boxArms{H, H, H, H}, true
	case 0x2550: // ═
		return boxArms{D, D, N, N}, true
	case 0x2551: // ║
		return boxArms{N, N, D, D}, true
	case 0x2552: // ╒
		return boxArms{N, D, N, L}, true
	case 0x2553: // ╓
		return boxArms{N, L, N, D}, true
	case 0x2554: // ╔
		return boxArms{N, D, N, D}, true
	case 0x2555: // ╕
		return boxArms{D, N, N, L}, true
	case 0x2556: // ╖
		return boxArms{L, N, N, D}, true
	case 0x2557: // ╗
		return boxArms{D, N, N, D}, true
	case 0x2558: // ╘
		return boxArms{N, D, L, N}, true
	case 0x2559: // ╙
		return boxArms{N, L, D, N}, true
	case 0x255A: // ╚
		return boxArms{N, D, D, N}, true
	case 0x255B: // ╛
		return boxArms{D, N, L, N}, true
	case 0x255C: // ╜
		return boxArms{L, N, D, N}, true
	case 0x255D: // ╝
		return boxArms{D, N, D, N}, true
	case 0x255E: // ╞
		return boxArms{N, D, L, L}, true
	case 0x255F: // ╟
		return boxArms{N, L, D, D}, true
	case 0x2560: // ╠
		return boxArms{N, D, D, D}, true
	case 0x2561: // ╡
		return boxArms{D, N, L, L}, true
	case 0x2562: // ╢
		return boxArms{L, N, D, D}, true
	case 0x2563: // ╣
		return boxArms{D, N, D, D}, true
	case 0x2564: // ╤
		return boxArms{D, D, N, L}, true
	case 0x2565: // ╥
		return boxArms{L, L, N, D}, true
	case 0x2566: // ╦
		return boxArms{D, D, N, D}, true
	case 0x2567: // ╧
		return boxArms{D, D, L, N}, true
	case 0x2568: // ╨
		return boxArms{L, L, D, N}, true
	case 0x2569: // ╩
		return boxArms{D, D, D, N}, true
	case 0x256A: // ╪
		return boxArms{D, D, L, L}, true
	case 0x256B: // ╫
		return boxArms{L, L, D, D}, true
	case 0x256C: // ╬
		return boxArms{D, D, D, D}, true
	case 0x2574: // ╴
		return boxArms{L, N, N, N}, true
	case 0x2575: // ╵
		return boxArms{N, N, L, N}, true
	case 0x2576: // ╶
		return boxArms{N, L, N, N}, true
	case 0x2577: // ╷
		return boxArms{N, N, N, L}, true
	case 0x2578: // ╸
		return boxArms{H, N, N, N}, true
	case 0x2579: // ╹
		return boxArms{N, N, H, N}, true
	case 0x257A: // ╺
		return boxArms{N, H, N, N}, true
	case 0x257B: // ╻
		return boxArms{N, N, N, H}, true
	case 0x257C: // ╼
		return boxArms{L, H, N, N}, true
	case 0x257D: // ╽
		return boxArms{N, N, L, H}, true
	case 0x257E: // ╾
		return boxArms{H, L, N, N}, true
	case 0x257F: // ╿
		return boxArms{N, N, H, L}, true
	default:
		return boxArms{}, false
	}
}

// paintUnderline draws single, double, curly, dotted, or dashed underlines.
func paintUnderline(cv *ui.Canvas, style vt.UnderlineStyle, x0, x1, baseY, cellH float32, col ui.Color) {
	if style == vt.UnderlineNone || x1 <= x0 {
		return
	}
	scale := cv.Scale()
	t := max(snapDPR(1.0, scale), 1.0/max(scale, 1))
	uy := snapDPR(baseY-t*1.5, scale)

	switch style {
	case vt.UnderlineSingle:
		cv.FillRect(geom.RectF{X: float64(x0), Y: float64(uy), W: float64(x1 - x0), H: float64(t)}, col)
	case vt.UnderlineDouble:
		cv.FillRect(geom.RectF{X: float64(x0), Y: float64(uy - t*2), W: float64(x1 - x0), H: float64(t)}, col)
		cv.FillRect(geom.RectF{X: float64(x0), Y: float64(uy), W: float64(x1 - x0), H: float64(t)}, col)
	case vt.UnderlineCurly:
		const step = float32(3.5)
		amp := min(max(cellH*0.1, 1.4), 2.2)
		up := true
		for x := x0; x < x1; x += step {
			nx := min(x+step, x1)
			y0, y1 := uy, uy-amp
			if !up {
				y0, y1 = uy-amp, uy
			}
			cv.Line([2]float32{x, y0}, [2]float32{nx, y1}, max(t, 1.1), col)
			up = !up
		}
	case vt.UnderlineDotted:
		dot := max(t*1.4, 1.4)
		stride := dot * 2.2
		for x := x0; x < x1; x += stride {
			w := min(dot, x1-x)
			cv.FillRect(geom.RectF{X: float64(x), Y: float64(uy), W: float64(w), H: float64(t)}, col)
		}
	case vt.UnderlineDashed:
		dash := float32(4.0)
		stride := float32(6.5)
		for x := x0; x < x1; x += stride {
			w := min(dash, x1-x)
			cv.FillRect(geom.RectF{X: float64(x), Y: float64(uy), W: float64(w), H: float64(t)}, col)
		}
	}
}
