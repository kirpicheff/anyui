package render

import "math"

// GradientStop задаёт цветовую точку градиента на позиции Pos в диапазоне [0..1].
type GradientStop struct {
	Pos   float32
	Color Color
}

// LinearGradient описывает линейный градиент в нормализованных координатах [0..1] прямоугольника.
type LinearGradient struct {
	StartX float32
	StartY float32
	EndX   float32
	EndY   float32
	Stops  []GradientStop
}

// RadialGradient описывает радиальный градиент в нормализованных координатах [0..1] прямоугольника.
type RadialGradient struct {
	CenterX float32
	CenterY float32
	Radius  float32
	Stops   []GradientStop
}

// BoxShadow описывает мягкую тень для прямоугольника со скруглением.
type BoxShadow struct {
	OffsetX float32
	OffsetY float32
	Blur    float32
	Spread  float32
	Color   Color
	Radii   CornerRadii
}

func sampleStops(stops []GradientStop, t float32) Color {
	if len(stops) == 0 {
		return Color{}
	}
	if len(stops) == 1 || t <= stops[0].Pos {
		return stops[0].Color
	}
	last := stops[len(stops)-1]
	if t >= last.Pos {
		return last.Color
	}
	for i := 0; i < len(stops)-1; i++ {
		a := stops[i]
		b := stops[i+1]
		if t >= a.Pos && t <= b.Pos {
			span := b.Pos - a.Pos
			if span <= 0 {
				return b.Color
			}
			return LerpColor(a.Color, b.Color, (t-a.Pos)/span)
		}
	}
	return last.Color
}

func lutIndex(t float32) int {
	if t <= 0 {
		return 0
	}
	if t >= 1 {
		return 255
	}
	return int(t*255 + 0.5)
}

func fillSolidSpan(pix []byte, off, count int, col Color) {
	if count <= 0 {
		return
	}
	b, g, r, a := col.B, col.G, col.R, col.A
	end := off + count*4
	for i := off; i < end; i += 4 {
		pix[i+0] = b
		pix[i+1] = g
		pix[i+2] = r
		pix[i+3] = a
	}
}

// FillLinearGradient заливает скруглённый прямоугольник линейным градиентом.
func (c *Canvas) FillLinearGradient(r Rect, cr CornerRadii, grad LinearGradient) {
	if r.Empty() || len(grad.Stops) == 0 {
		return
	}
	area := c.CurrentClip().Intersect(r)
	if area.Empty() {
		return
	}
	c.AddDirtyRect(area)

	hx := float32(r.W) * 0.5
	hy := float32(r.H) * 0.5
	cr = clampRadii(cr, hx, hy)
	cx := float32(r.X) + hx
	cy := float32(r.Y) + hy

	// Предрасчёт 1D LUT (256 шагов) на стеке без аллокаций в куче
	var lut [256]Color
	allOpaque := true
	for i := 0; i < 256; i++ {
		col := sampleStops(grad.Stops, float32(i)/255.0)
		lut[i] = col
		if col.A < 255 {
			allOpaque = false
		}
	}

	maxR := cr.TL
	if cr.TR > maxR {
		maxR = cr.TR
	}
	if cr.BR > maxR {
		maxR = cr.BR
	}
	if cr.BL > maxR {
		maxR = cr.BL
	}
	hasCorners := maxR > 0
	pad := 0
	if hasCorners {
		pad = int(math.Ceil(float64(maxR))) + 1
	}

	areaEndX := area.X + area.W
	areaEndY := area.Y + area.H
	innerY0 := r.Y + pad
	innerY1 := r.Y + r.H - pad
	innerX0 := r.X + pad
	innerX1 := r.X + r.W - pad
	if innerX0 < area.X {
		innerX0 = area.X
	}
	if innerX0 > areaEndX {
		innerX0 = areaEndX
	}
	if innerX1 < innerX0 {
		innerX1 = innerX0
	}
	if innerX1 > areaEndX {
		innerX1 = areaEndX
	}

	sx := float32(r.X) + grad.StartX*float32(r.W)
	sy := float32(r.Y) + grad.StartY*float32(r.H)
	ex := float32(r.X) + grad.EndX*float32(r.W)
	ey := float32(r.Y) + grad.EndY*float32(r.H)

	vx := ex - sx
	vy := ey - sy
	lenSq := vx*vx + vy*vy

	// Быстрая ветка: вертикальный градиент (или вырожденный градиент с одним цветом)
	if lenSq <= 1e-6 || math.Abs(float64(vx)) < 1e-4 {
		invVy := float32(0)
		if lenSq > 1e-6 {
			invVy = vy / lenSq
		}
		for y := area.Y; y < areaEndY; y++ {
			py := float32(y) + 0.5
			var t float32
			if lenSq > 1e-6 {
				t = (py - sy) * invVy
			}
			col := lut[lutIndex(t)]
			if col.A == 0 {
				continue
			}

			inCornerRow := hasCorners && (y < innerY0 || y >= innerY1)
			rowBase := y * c.Width * 4
			if !inCornerRow {
				if col.A == 255 {
					fillSolidSpan(c.Pixels, rowBase+area.X*4, area.W, col)
				} else {
					for x := area.X; x < areaEndX; x++ {
						c.blendPixelUnchecked(x, y, col, 255)
					}
				}
				continue
			}

			for x := area.X; x < innerX0; x++ {
				dist := roundedBoxSDF(float32(x)+0.5, py, cx, cy, hx, hy, cr)
				cov := clamp01(0.5 - dist)
				if cov > 0 {
					c.blendPixelUnchecked(x, y, col, uint8(cov*255+0.5))
				}
			}
			if innerX1 > innerX0 {
				if col.A == 255 {
					fillSolidSpan(c.Pixels, rowBase+innerX0*4, innerX1-innerX0, col)
				} else {
					for x := innerX0; x < innerX1; x++ {
						c.blendPixelUnchecked(x, y, col, 255)
					}
				}
			}
			for x := innerX1; x < areaEndX; x++ {
				dist := roundedBoxSDF(float32(x)+0.5, py, cx, cy, hx, hy, cr)
				cov := clamp01(0.5 - dist)
				if cov > 0 {
					c.blendPixelUnchecked(x, y, col, uint8(cov*255+0.5))
				}
			}
		}
		return
	}

	// Быстрая ветка: горизонтальный градиент — предрасчёт одной строки и copy по строкам
	if math.Abs(float64(vy)) < 1e-4 {
		invVx := vx / lenSq
		if allOpaque {
			rowBuf := make([]byte, area.W*4)
			t := (float32(area.X) + 0.5 - sx) * invVx
			for i := 0; i < area.W; i++ {
				col := lut[lutIndex(t)]
				off := i * 4
				rowBuf[off+0] = col.B
				rowBuf[off+1] = col.G
				rowBuf[off+2] = col.R
				rowBuf[off+3] = 255
				t += invVx
			}
			rowBytes := area.W * 4
			midOff := (innerX0 - area.X) * 4
			midBytes := (innerX1 - innerX0) * 4

			for y := area.Y; y < areaEndY; y++ {
				dstRow := (y*c.Width + area.X) * 4
				inCornerRow := hasCorners && (y < innerY0 || y >= innerY1)
				if !inCornerRow {
					copy(c.Pixels[dstRow:dstRow+rowBytes], rowBuf)
					continue
				}
				py := float32(y) + 0.5
				for x := area.X; x < innerX0; x++ {
					dist := roundedBoxSDF(float32(x)+0.5, py, cx, cy, hx, hy, cr)
					cov := clamp01(0.5 - dist)
					if cov > 0 {
						so := (x - area.X) * 4
						col := Color{B: rowBuf[so+0], G: rowBuf[so+1], R: rowBuf[so+2], A: 255}
						c.blendPixelUnchecked(x, y, col, uint8(cov*255+0.5))
					}
				}
				if midBytes > 0 {
					dstMid := (y*c.Width + innerX0) * 4
					copy(c.Pixels[dstMid:dstMid+midBytes], rowBuf[midOff:midOff+midBytes])
				}
				for x := innerX1; x < areaEndX; x++ {
					dist := roundedBoxSDF(float32(x)+0.5, py, cx, cy, hx, hy, cr)
					cov := clamp01(0.5 - dist)
					if cov > 0 {
						so := (x - area.X) * 4
						col := Color{B: rowBuf[so+0], G: rowBuf[so+1], R: rowBuf[so+2], A: 255}
						c.blendPixelUnchecked(x, y, col, uint8(cov*255+0.5))
					}
				}
			}
			return
		}

		// Горизонтальный градиент с прозрачностью
		rowCols := make([]Color, area.W)
		t := (float32(area.X) + 0.5 - sx) * invVx
		for i := 0; i < area.W; i++ {
			rowCols[i] = lut[lutIndex(t)]
			t += invVx
		}
		for y := area.Y; y < areaEndY; y++ {
			py := float32(y) + 0.5
			inCornerRow := hasCorners && (y < innerY0 || y >= innerY1)
			if !inCornerRow {
				for x := area.X; x < areaEndX; x++ {
					col := rowCols[x-area.X]
					if col.A == 255 {
						off := (y*c.Width + x) * 4
						c.Pixels[off+0] = col.B
						c.Pixels[off+1] = col.G
						c.Pixels[off+2] = col.R
						c.Pixels[off+3] = 255
					} else if col.A > 0 {
						c.blendPixelUnchecked(x, y, col, 255)
					}
				}
				continue
			}
			for x := area.X; x < areaEndX; x++ {
				col := rowCols[x-area.X]
				if col.A == 0 {
					continue
				}
				if x >= innerX0 && x < innerX1 {
					if col.A == 255 {
						off := (y*c.Width + x) * 4
						c.Pixels[off+0] = col.B
						c.Pixels[off+1] = col.G
						c.Pixels[off+2] = col.R
						c.Pixels[off+3] = 255
					} else {
						c.blendPixelUnchecked(x, y, col, 255)
					}
					continue
				}
				dist := roundedBoxSDF(float32(x)+0.5, py, cx, cy, hx, hy, cr)
				cov := clamp01(0.5 - dist)
				if cov > 0 {
					c.blendPixelUnchecked(x, y, col, uint8(cov*255+0.5))
				}
			}
		}
		return
	}

	// Произвольный (диагональный) градиент с инкрементальным шагом по X и LUT
	invLenSq := 1.0 / lenSq
	dtX := vx * invLenSq
	startPX := float32(area.X) + 0.5 - sx

	for y := area.Y; y < areaEndY; y++ {
		py := float32(y) + 0.5
		t := (startPX*vx + (py-sy)*vy) * invLenSq
		inCornerRow := hasCorners && (y < innerY0 || y >= innerY1)

		if !inCornerRow {
			rowBase := y * c.Width * 4
			for x := area.X; x < areaEndX; x++ {
				col := lut[lutIndex(t)]
				t += dtX
				if col.A == 255 {
					off := rowBase + x*4
					c.Pixels[off+0] = col.B
					c.Pixels[off+1] = col.G
					c.Pixels[off+2] = col.R
					c.Pixels[off+3] = 255
				} else if col.A > 0 {
					c.blendPixelUnchecked(x, y, col, 255)
				}
			}
			continue
		}

		rowBase := y * c.Width * 4
		for x := area.X; x < areaEndX; x++ {
			col := lut[lutIndex(t)]
			t += dtX
			if col.A == 0 {
				continue
			}
			if x >= innerX0 && x < innerX1 {
				if col.A == 255 {
					off := rowBase + x*4
					c.Pixels[off+0] = col.B
					c.Pixels[off+1] = col.G
					c.Pixels[off+2] = col.R
					c.Pixels[off+3] = 255
				} else {
					c.blendPixelUnchecked(x, y, col, 255)
				}
				continue
			}
			dist := roundedBoxSDF(float32(x)+0.5, py, cx, cy, hx, hy, cr)
			cov := clamp01(0.5 - dist)
			if cov > 0 {
				c.blendPixelUnchecked(x, y, col, uint8(cov*255+0.5))
			}
		}
	}
}

// FillRadialGradient заливает скруглённый прямоугольник радиальным градиентом.
func (c *Canvas) FillRadialGradient(r Rect, cr CornerRadii, grad RadialGradient) {
	if r.Empty() || len(grad.Stops) == 0 {
		return
	}
	area := c.CurrentClip().Intersect(r)
	if area.Empty() {
		return
	}
	c.AddDirtyRect(area)

	hx := float32(r.W) * 0.5
	hy := float32(r.H) * 0.5
	cr = clampRadii(cr, hx, hy)
	cx := float32(r.X) + hx
	cy := float32(r.Y) + hy

	gcx := float32(r.X) + grad.CenterX*float32(r.W)
	gcy := float32(r.Y) + grad.CenterY*float32(r.H)
	maxSide := float32(r.W)
	if float32(r.H) > maxSide {
		maxSide = float32(r.H)
	}
	rad := grad.Radius * maxSide
	if rad <= 1e-3 {
		rad = 1
	}

	for y := area.Y; y < area.Y+area.H; y++ {
		py := float32(y) + 0.5
		for x := area.X; x < area.X+area.W; x++ {
			px := float32(x) + 0.5
			dist := roundedBoxSDF(px, py, cx, cy, hx, hy, cr)
			cov := clamp01(0.5 - dist)
			if cov <= 0 {
				continue
			}

			t := float32(math.Hypot(float64(px-gcx), float64(py-gcy))) / rad
			col := sampleStops(grad.Stops, t)
			if col.A > 0 {
				c.blendPixelUnchecked(x, y, col, uint8(cov*255+0.5))
			}
		}
	}
}

// DrawBoxShadow рисует мягкую SDF-тень вокруг прямоугольника r.
func (c *Canvas) DrawBoxShadow(r Rect, sh BoxShadow) {
	c.drawBoxShadowInternal(r, sh, false)
}

// DrawBoxShadowOuter рисует мягкую SDF-тень вокруг непрозрачного прямоугольника r,
// пропуская внутреннюю область r, которая будет полностью перекрыта непрозрачным фоном.
func (c *Canvas) DrawBoxShadowOuter(r Rect, sh BoxShadow) {
	c.drawBoxShadowInternal(r, sh, true)
}

func shadowSmoothAlpha(dist, halfBlur float32) uint8 {
	if dist >= halfBlur {
		return 0
	}
	if dist <= -halfBlur {
		return 255
	}
	u := clamp01((halfBlur - dist) / (2 * halfBlur))
	alpha := u * u * (3 - 2*u)
	return uint8(alpha*255 + 0.5)
}

func (c *Canvas) drawBoxShadowInternal(r Rect, sh BoxShadow, skipInner bool) {
	if r.Empty() || sh.Color.A == 0 {
		return
	}
	blur := sh.Blur
	if blur < 0 {
		blur = 0
	}

	pad := int(math.Ceil(float64(blur + sh.Spread)))
	if pad < 1 {
		pad = 1
	}
	bounds := Rect{
		X: r.X + int(math.Round(float64(sh.OffsetX))) - pad,
		Y: r.Y + int(math.Round(float64(sh.OffsetY))) - pad,
		W: r.W + pad*2,
		H: r.H + pad*2,
	}
	area := c.CurrentClip().Intersect(bounds)
	if area.Empty() {
		return
	}
	c.AddDirtyRect(area)

	hx := float32(r.W)*0.5 + sh.Spread
	hy := float32(r.H)*0.5 + sh.Spread
	if hx < 0 {
		hx = 0
	}
	if hy < 0 {
		hy = 0
	}
	cr := CornerRadii{
		TL: sh.Radii.TL + sh.Spread,
		TR: sh.Radii.TR + sh.Spread,
		BR: sh.Radii.BR + sh.Spread,
		BL: sh.Radii.BL + sh.Spread,
	}
	cr = clampRadii(cr, hx, hy)

	cx := float32(r.X) + float32(r.W)*0.5 + sh.OffsetX
	cy := float32(r.Y) + float32(r.H)*0.5 + sh.OffsetY

	halfBlur := blur * 0.5
	if halfBlur < 0.5 {
		halfBlur = 0.5
	}

	// Границы прямых участков (вне 4 угловых областей скругления), где SDF одномерна (без Sqrt).
	maxRadL := cr.TL
	if cr.BL > maxRadL {
		maxRadL = cr.BL
	}
	maxRadR := cr.TR
	if cr.BR > maxRadR {
		maxRadR = cr.BR
	}
	maxRadT := cr.TL
	if cr.TR > maxRadT {
		maxRadT = cr.TR
	}
	maxRadB := cr.BL
	if cr.BR > maxRadB {
		maxRadB = cr.BR
	}

	// Безопасные границы прямых участков: внутри [sx0..sx1) по X и [sy0..sy1) по Y
	// углы не влияют на SDF и гарантированно distX <= -halfBlur / distY <= -halfBlur.
	edgeL := maxRadL
	if halfBlur > edgeL {
		edgeL = halfBlur
	}
	edgeR := maxRadR
	if halfBlur > edgeR {
		edgeR = halfBlur
	}
	edgeT := maxRadT
	if halfBlur > edgeT {
		edgeT = halfBlur
	}
	edgeB := maxRadB
	if halfBlur > edgeB {
		edgeB = halfBlur
	}
	sx0 := int(math.Ceil(float64(cx - hx + edgeL)))
	sx1 := int(math.Floor(float64(cx + hx - edgeR)))
	sy0 := int(math.Ceil(float64(cy - hy + edgeT)))
	sy1 := int(math.Floor(float64(cy + hy - edgeB)))

	// Дополнительно для skipInner вычисляем безопасную дырку строго внутри непрозрачного r.
	var hole Rect
	if skipInner {
		rRadL := sh.Radii.TL
		if sh.Radii.BL > rRadL {
			rRadL = sh.Radii.BL
		}
		rRadR := sh.Radii.TR
		if sh.Radii.BR > rRadR {
			rRadR = sh.Radii.BR
		}
		rRadT := sh.Radii.TL
		if sh.Radii.TR > rRadT {
			rRadT = sh.Radii.TR
		}
		rRadB := sh.Radii.BL
		if sh.Radii.BR > rRadB {
			rRadB = sh.Radii.BR
		}
		hx0 := r.X + int(math.Ceil(float64(rRadL)))
		hx1 := r.X + r.W - int(math.Ceil(float64(rRadR)))
		hy0 := r.Y + int(math.Ceil(float64(rRadT)))
		hy1 := r.Y + r.H - int(math.Ceil(float64(rRadB)))
		if hx1 > hx0 && hy1 > hy0 {
			hole = Rect{X: hx0, Y: hy0, W: hx1 - hx0, H: hy1 - hy0}
		}
	}

	areaEndX := area.X + area.W
	areaEndY := area.Y + area.H
	hasStraightX := sx1 > sx0
	hasStraightY := sy1 > sy0

	// Внутренний сплошной прямоугольник (dist <= -halfBlur), где alpha == 255.
	solidX0 := int(math.Ceil(float64(cx - hx + halfBlur)))
	solidX1 := int(math.Floor(float64(cx + hx - halfBlur)))
	solidY0 := int(math.Ceil(float64(cy - hy + halfBlur)))
	solidY1 := int(math.Floor(float64(cy + hy - halfBlur)))
	if solidX0 < sx0 {
		solidX0 = sx0
	}
	if solidX1 > sx1 {
		solidX1 = sx1
	}
	if solidY0 < sy0 {
		solidY0 = sy0
	}
	if solidY1 > sy1 {
		solidY1 = sy1
	}

	for y := area.Y; y < areaEndY; y++ {
		py := float32(y) + 0.5
		dy := py - cy
		if dy < 0 {
			dy = -dy
		}
		distY := dy - hy
		if distY >= halfBlur {
			continue
		}

		inMidY := hasStraightY && y >= sy0 && y < sy1
		inHoleY := skipInner && !hole.Empty() && y >= hole.Y && y < hole.Y+hole.H

		// 1. Средняя вертикальная зона (вне верхних и нижних углов): SDF зависит только от X.
		if inMidY {
			// Левая кромка: от area.X до min(areaEndX, solidX0)
			leftEnd := areaEndX
			if solidX0 < leftEnd {
				leftEnd = solidX0
			}
			for x := area.X; x < leftEnd; x++ {
				if inHoleY && x >= hole.X && x < hole.X+hole.W {
					x = hole.X + hole.W - 1
					continue
				}
				dx := (float32(x) + 0.5) - cx
				if dx < 0 {
					dx = -dx
				}
				if a := shadowSmoothAlpha(dx-hx, halfBlur); a > 0 {
					c.blendPixelUnchecked(x, y, sh.Color, a)
				}
			}
			// Центральная сплошная часть: [solidX0..solidX1)
			midStart := area.X
			if solidX0 > midStart {
				midStart = solidX0
			}
			midEnd := areaEndX
			if solidX1 < midEnd {
				midEnd = solidX1
			}
			if midStart < midEnd {
				if inHoleY {
					// Рисуем только узкие куски за пределами hole
					hEnd := hole.X + hole.W
					for x := midStart; x < midEnd; x++ {
						if x >= hole.X && x < hEnd {
							x = hEnd - 1
							continue
						}
						c.blendPixelUnchecked(x, y, sh.Color, 255)
					}
				} else if y >= solidY0 && y < solidY1 {
					for x := midStart; x < midEnd; x++ {
						c.blendPixelUnchecked(x, y, sh.Color, 255)
					}
				} else if a := shadowSmoothAlpha(distY, halfBlur); a > 0 {
					for x := midStart; x < midEnd; x++ {
						c.blendPixelUnchecked(x, y, sh.Color, a)
					}
				}
			}
			// Правая кромка: от max(area.X, solidX1) до areaEndX
			rightStart := area.X
			if solidX1 > rightStart {
				rightStart = solidX1
			}
			if rightStart < leftEnd {
				rightStart = leftEnd
			}
			for x := rightStart; x < areaEndX; x++ {
				if inHoleY && x >= hole.X && x < hole.X+hole.W {
					x = hole.X + hole.W - 1
					continue
				}
				dx := (float32(x) + 0.5) - cx
				if dx < 0 {
					dx = -dx
				}
				if a := shadowSmoothAlpha(dx-hx, halfBlur); a > 0 {
					c.blendPixelUnchecked(x, y, sh.Color, a)
				}
			}
			continue
		}

		// 2. Верхняя и нижняя полосы: 2 угловых участка (с SDF) + прямой центральный участок (без SDF).
		// Левый угол: [area.X .. min(areaEndX, sx0))
		leftCornerEnd := areaEndX
		if hasStraightX && sx0 < leftCornerEnd {
			leftCornerEnd = sx0
		}
		for x := area.X; x < leftCornerEnd; x++ {
			if inHoleY && x >= hole.X && x < hole.X+hole.W {
				x = hole.X + hole.W - 1
				continue
			}
			dist := roundedBoxSDF(float32(x)+0.5, py, cx, cy, hx, hy, cr)
			if a := shadowSmoothAlpha(dist, halfBlur); a > 0 {
				c.blendPixelUnchecked(x, y, sh.Color, a)
			}
		}

		// Прямой центральный участок сверху/снизу: [max(area.X, sx0) .. min(areaEndX, sx1))
		if hasStraightX {
			cStart := area.X
			if sx0 > cStart {
				cStart = sx0
			}
			cEnd := areaEndX
			if sx1 < cEnd {
				cEnd = sx1
			}
			if cStart < cEnd {
				if a := shadowSmoothAlpha(distY, halfBlur); a > 0 {
					if inHoleY {
						hEnd := hole.X + hole.W
						for x := cStart; x < cEnd; x++ {
							if x >= hole.X && x < hEnd {
								x = hEnd - 1
								continue
							}
							c.blendPixelUnchecked(x, y, sh.Color, a)
						}
					} else {
						for x := cStart; x < cEnd; x++ {
							c.blendPixelUnchecked(x, y, sh.Color, a)
						}
					}
				}
			}
		}

		// Правый угол: [max(area.X, sx1) .. areaEndX)
		if hasStraightX {
			rightCornerStart := area.X
			if sx1 > rightCornerStart {
				rightCornerStart = sx1
			}
			if rightCornerStart < leftCornerEnd {
				rightCornerStart = leftCornerEnd
			}
			for x := rightCornerStart; x < areaEndX; x++ {
				if inHoleY && x >= hole.X && x < hole.X+hole.W {
					x = hole.X + hole.W - 1
					continue
				}
				dist := roundedBoxSDF(float32(x)+0.5, py, cx, cy, hx, hy, cr)
				if a := shadowSmoothAlpha(dist, halfBlur); a > 0 {
					c.blendPixelUnchecked(x, y, sh.Color, a)
				}
			}
		}
	}
}

// BackdropBlur выполняет быстрое многопроходное размытие фона под областью r (Glassmorphism).
func (c *Canvas) BackdropBlur(r Rect, radius int, cr CornerRadii) {
	if radius <= 0 || r.Empty() {
		return
	}
	area := c.CurrentClip().Intersect(r)
	if area.Empty() {
		return
	}
	c.AddDirtyRect(area)

	w, h := area.W, area.H
	bufA := make([]byte, w*h*4)
	bufB := make([]byte, w*h*4)

	for y := 0; y < h; y++ {
		srcOff := ((area.Y+y)*c.Width + area.X) * 4
		copy(bufA[y*w*4:(y+1)*w*4], c.Pixels[srcOff:srcOff+w*4])
	}

	// 2 прохода box-blur дают визуально гладкий результат, близкий к гауссовому размытию
	for pass := 0; pass < 2; pass++ {
		boxBlurH(bufA, bufB, w, h, radius)
		boxBlurV(bufB, bufA, w, h, radius)
	}

	hx := float32(r.W) * 0.5
	hy := float32(r.H) * 0.5
	cr = clampRadii(cr, hx, hy)
	cx := float32(r.X) + hx
	cy := float32(r.Y) + hy
	hasCorners := cr.TL > 0 || cr.TR > 0 || cr.BR > 0 || cr.BL > 0

	for y := 0; y < h; y++ {
		py := float32(area.Y+y) + 0.5
		for x := 0; x < w; x++ {
			off := (y*w + x) * 4
			col := Color{
				B: bufA[off+0],
				G: bufA[off+1],
				R: bufA[off+2],
				A: 255,
			}
			if !hasCorners {
				dstOff := ((area.Y+y)*c.Width + (area.X + x)) * 4
				c.Pixels[dstOff+0] = col.B
				c.Pixels[dstOff+1] = col.G
				c.Pixels[dstOff+2] = col.R
				c.Pixels[dstOff+3] = 255
				continue
			}

			dist := roundedBoxSDF(float32(area.X+x)+0.5, py, cx, cy, hx, hy, cr)
			cov := clamp01(0.5 - dist)
			if cov > 0 {
				c.blendPixelUnchecked(area.X+x, area.Y+y, col, uint8(cov*255+0.5))
			}
		}
	}
}

func boxBlurH(src, dst []byte, w, h, r int) {
	div := 2*r + 1
	for y := 0; y < h; y++ {
		row := y * w * 4
		var sumB, sumG, sumR int
		for k := -r; k <= r; k++ {
			kx := k
			if kx < 0 {
				kx = 0
			} else if kx >= w {
				kx = w - 1
			}
			off := row + kx*4
			sumB += int(src[off+0])
			sumG += int(src[off+1])
			sumR += int(src[off+2])
		}
		for x := 0; x < w; x++ {
			out := row + x*4
			dst[out+0] = uint8(sumB / div)
			dst[out+1] = uint8(sumG / div)
			dst[out+2] = uint8(sumR / div)
			dst[out+3] = 255

			xAdd := x + r + 1
			if xAdd >= w {
				xAdd = w - 1
			}
			xSub := x - r
			if xSub < 0 {
				xSub = 0
			}
			addOff := row + xAdd*4
			subOff := row + xSub*4
			sumB += int(src[addOff+0]) - int(src[subOff+0])
			sumG += int(src[addOff+1]) - int(src[subOff+1])
			sumR += int(src[addOff+2]) - int(src[subOff+2])
		}
	}
}

func boxBlurV(src, dst []byte, w, h, r int) {
	div := 2*r + 1
	for x := 0; x < w; x++ {
		var sumB, sumG, sumR int
		for k := -r; k <= r; k++ {
			ky := k
			if ky < 0 {
				ky = 0
			} else if ky >= h {
				ky = h - 1
			}
			off := (ky*w + x) * 4
			sumB += int(src[off+0])
			sumG += int(src[off+1])
			sumR += int(src[off+2])
		}
		for y := 0; y < h; y++ {
			out := (y*w + x) * 4
			dst[out+0] = uint8(sumB / div)
			dst[out+1] = uint8(sumG / div)
			dst[out+2] = uint8(sumR / div)
			dst[out+3] = 255

			yAdd := y + r + 1
			if yAdd >= h {
				yAdd = h - 1
			}
			ySub := y - r
			if ySub < 0 {
				ySub = 0
			}
			addOff := (yAdd*w + x) * 4
			subOff := (ySub*w + x) * 4
			sumB += int(src[addOff+0]) - int(src[subOff+0])
			sumG += int(src[addOff+1]) - int(src[subOff+1])
			sumR += int(src[addOff+2]) - int(src[subOff+2])
		}
	}
}

