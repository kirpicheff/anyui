package ui

import (
	"fmt"
	"runtime"
	"time"

	"github.com/kirpicheff/anyui/platform"
	"github.com/kirpicheff/anyui/render"
)

const (
	profilerHistoryCap       = 60
	profilerMemSamplePeriod  = 500 * time.Millisecond
	profilerFPSWindow        = time.Second
	profilerBudgetFrameMs    = 16.667
	profilerOverlayPaddingDp = 10
)

// ProfilerStats содержит снимок метрик производительности рендера UI.
type ProfilerStats struct {
	FPS              float64       // Частота отрисованных кадров за последнюю секунду (в простое 0).
	FrameTime        time.Duration // Длительность последнего отрисованного кадра.
	AvgFrameTime     time.Duration // Средняя длительность кадра за скользящее окно истории.
	MaxFrameTime     time.Duration // Пиковая длительность кадра за скользящее окно истории.
	AllocsPerSec     float64       // Среднее число аллокаций в секунду (обновляется раз в 500 мс).
	AllocBytesPerSec uint64        // Объём аллоцированной памяти в байтах в секунду.
	HeapAlloc        uint64        // Текущий объём живых объектов в куче (байт).
	NumGoroutine     int           // Текущее число горутин.
	FramesTotal      uint64        // Общее число отрисованных кадров с момента включения профилировщика.
}

type profilerState struct {
	configured    bool
	overlay       bool
	toggleKey     uint32
	disableHotkey bool
	pprofAddrFn   func() string

	frameDurations [profilerHistoryCap]time.Duration
	frameTimes     [profilerHistoryCap]time.Time
	histHead       int
	histCount      int

	lastFrame   time.Duration
	avgFrame    time.Duration
	maxFrame    time.Duration
	fps         float64
	framesTotal uint64
	frameStart  time.Time

	lastMemSample    time.Time
	lastMallocs      uint64
	lastTotalAlloc   uint64
	allocsPerSec     float64
	allocBytesPerSec uint64
	heapAlloc        uint64
	numGoroutine     int
}

// ConfigureProfiler настраивает встроенный профилировщик UI для данного контекста.
// Горячая клавиша переключения оверлея активна только после вызова ConfigureProfiler
// (если disableHotkey == false).
func (c *Context) ConfigureProfiler(overlay bool, toggleKey uint32, disableHotkey bool, pprofAddrFn func() string) {
	if c == nil {
		return
	}
	if toggleKey == 0 {
		toggleKey = KeyF12
	}
	c.profiler.configured = true
	c.profiler.toggleKey = toggleKey
	c.profiler.disableHotkey = disableHotkey
	c.profiler.pprofAddrFn = pprofAddrFn
	if overlay {
		c.SetProfilerOverlay(true)
	}
}

// SetProfilerOverlay включает или выключает HUD-оверлей профилировщика.
func (c *Context) SetProfilerOverlay(enabled bool) {
	if c == nil || c.profiler.overlay == enabled {
		return
	}
	c.profiler.overlay = enabled
	if enabled {
		c.sampleProfilerMem(c.Now(), true)
	}
	c.paintRequested = true
	c.RequestRedraw()
}

// ProfilerOverlay возвращает true, если HUD-оверлей профилировщика сейчас отображается.
func (c *Context) ProfilerOverlay() bool {
	if c == nil {
		return false
	}
	return c.profiler.overlay
}

// ProfilerStats возвращает текущий снимок метрик производительности UI.
func (c *Context) ProfilerStats() ProfilerStats {
	if c == nil {
		return ProfilerStats{}
	}
	if c.profiler.lastMemSample.IsZero() {
		c.sampleProfilerMem(c.Now(), true)
	}
	return ProfilerStats{
		FPS:              c.profiler.fps,
		FrameTime:        c.profiler.lastFrame,
		AvgFrameTime:     c.profiler.avgFrame,
		MaxFrameTime:     c.profiler.maxFrame,
		AllocsPerSec:     c.profiler.allocsPerSec,
		AllocBytesPerSec: c.profiler.allocBytesPerSec,
		HeapAlloc:        c.profiler.heapAlloc,
		NumGoroutine:     c.profiler.numGoroutine,
		FramesTotal:      c.profiler.framesTotal,
	}
}

func (c *Context) profilerOverlayActive() bool {
	return c != nil && c.profiler.overlay
}

func (c *Context) profilerHandleKeyDown(code uint32, mods platform.Modifiers) bool {
	p := &c.profiler
	if !p.configured || p.disableHotkey || code == 0 || code != p.toggleKey {
		return false
	}
	if mods.Ctrl || mods.Alt || mods.Shift || mods.Win {
		return false
	}
	c.SetProfilerOverlay(!p.overlay)
	return true
}

func (c *Context) profilerBeginFrame() {
	if !c.profiler.overlay && !c.profiler.configured {
		c.profiler.frameStart = time.Time{}
		return
	}
	c.profiler.frameStart = time.Now()
}

func (c *Context) profilerFinishFrame() {
	start := c.profiler.frameStart
	if start.IsZero() {
		return
	}
	c.profiler.frameStart = time.Time{}
	c.profilerEndFrame(start)
}

func (c *Context) profilerEndFrame(start time.Time) {
	if start.IsZero() {
		return
	}
	dur := time.Since(start)
	now := c.Now()
	p := &c.profiler

	p.framesTotal++
	p.lastFrame = dur
	p.frameDurations[p.histHead] = dur
	p.frameTimes[p.histHead] = now
	p.histHead = (p.histHead + 1) % profilerHistoryCap
	if p.histCount < profilerHistoryCap {
		p.histCount++
	}

	var sum time.Duration
	var maxD time.Duration
	recentCount := 0
	var oldestRecent time.Time
	cutoff := now.Add(-profilerFPSWindow)

	for i := 0; i < p.histCount; i++ {
		d := p.frameDurations[i]
		sum += d
		if d > maxD {
			maxD = d
		}
		ft := p.frameTimes[i]
		if !ft.Before(cutoff) {
			recentCount++
			if oldestRecent.IsZero() || ft.Before(oldestRecent) {
				oldestRecent = ft
			}
		}
	}

	if p.histCount > 0 {
		p.avgFrame = sum / time.Duration(p.histCount)
		p.maxFrame = maxD
	}

	if recentCount <= 1 {
		p.fps = float64(recentCount)
	} else {
		span := now.Sub(oldestRecent).Seconds()
		if span >= 0.05 {
			p.fps = float64(recentCount-1) / span
		} else {
			p.fps = float64(recentCount)
		}
	}

	if p.overlay {
		c.sampleProfilerMem(now, false)
	}
}

func (c *Context) sampleProfilerMem(now time.Time, force bool) {
	p := &c.profiler
	if !force && !p.lastMemSample.IsZero() && now.Sub(p.lastMemSample) < profilerMemSamplePeriod {
		return
	}
	var ms runtime.MemStats
	runtime.ReadMemStats(&ms)
	p.heapAlloc = ms.HeapAlloc
	p.numGoroutine = runtime.NumGoroutine()

	if !p.lastMemSample.IsZero() {
		dt := now.Sub(p.lastMemSample).Seconds()
		if dt > 0 {
			if ms.Mallocs >= p.lastMallocs {
				p.allocsPerSec = float64(ms.Mallocs-p.lastMallocs) / dt
			}
			if ms.TotalAlloc >= p.lastTotalAlloc {
				p.allocBytesPerSec = uint64(float64(ms.TotalAlloc-p.lastTotalAlloc) / dt)
			}
		}
	}
	p.lastMallocs = ms.Mallocs
	p.lastTotalAlloc = ms.TotalAlloc
	p.lastMemSample = now
}

func (c *Context) profilerOverlayRect() render.Rect {
	if !c.profiler.overlay || c.Canvas == nil || c.Font == nil {
		return render.Rect{}
	}
	cw, ch := c.Canvas.Width, c.Canvas.Height
	if cw <= 0 || ch <= 0 {
		return render.Rect{}
	}

	p := &c.profiler
	pprofAddr := ""
	if p.pprofAddrFn != nil {
		pprofAddr = p.pprofAddrFn()
	}

	boxW := c.Scale(276).Int()
	if boxW > cw-c.Scale(16).Int() {
		boxW = cw - c.Scale(16).Int()
	}
	if boxW < c.Scale(160).Int() {
		return render.Rect{}
	}

	pad := c.Scale(profilerOverlayPaddingDp).Int()
	innerPad := c.Scale(8).Int()
	lineH := c.Scale(15).Int()
	graphH := c.Scale(28).Int()
	gap := c.Scale(4).Int()

	linesCount := 6 // Заголовок + FPS + Frame + Allocs + Heap + Dirty/DPI
	if pprofAddr != "" {
		linesCount++
	}
	boxH := innerPad*2 + linesCount*lineH + graphH + gap*2
	if boxH > ch-pad*2 {
		boxH = ch - pad*2
	}
	if boxH <= innerPad*2 {
		return render.Rect{}
	}

	box := render.Rect{
		X: cw - boxW - pad,
		Y: pad,
		W: boxW,
		H: boxH,
	}
	if box.X < pad {
		box.X = pad
	}
	return box.Intersect(render.Rect{X: 0, Y: 0, W: cw, H: ch})
}

func (c *Context) drawProfilerOverlay() {
	box := c.profilerOverlayRect()
	if box.Empty() {
		return
	}
	cw, ch := c.Canvas.Width, c.Canvas.Height
	p := &c.profiler
	pprofAddr := ""
	if p.pprofAddrFn != nil {
		pprofAddr = p.pprofAddrFn()
	}

	innerPad := c.Scale(8).Int()
	lineH := c.Scale(15).Int()
	graphH := c.Scale(28).Int()
	gap := c.Scale(4).Int()

	bgCol := render.RGBA(12, 16, 26, 224)
	borderCol := c.Theme.Accent.WithAlpha(165)
	textCol := render.RGBA(236, 240, 248, 255)
	mutedCol := render.RGBA(162, 174, 196, 255)
	goodCol := render.RGBA(74, 222, 128, 255)
	warnCol := render.RGBA(250, 204, 21, 255)
	badCol := render.RGBA(248, 113, 113, 255)

	c.Canvas.PushClip(box)
	defer c.Canvas.PopClip()

	c.Canvas.DrawRoundedBox(box, c.ScaleF(6), bgCol, 1.0, borderCol)

	x := Px(box.X + innerPad)
	y := box.Y + innerPad

	// Заголовок
	c.DrawTextMono(x, Px(y), "AnyUI Profiler", 11, c.Theme.Accent)
	if !p.disableHotkey && p.configured && p.toggleKey == KeyF12 {
		hint := "F12"
		hw, _ := c.Font.MeasureTextStyled(hint, c.Scale(10).Int(), render.FontMono)
		c.DrawTextMono(Px(box.X+box.W-innerPad-hw), Px(y+c.Scale(1).Int()), hint, 10, mutedCol)
	}
	y += lineH

	// FPS и счётчик кадров
	fpsLine := fmt.Sprintf("FPS: %5.1f   Frames: %d", p.fps, p.framesTotal)
	c.DrawTextMono(x, Px(y), fpsLine, 10, textCol)
	y += lineH

	// Время кадра (last / avg / max)
	lastMs := float64(p.lastFrame) / 1e6
	avgMs := float64(p.avgFrame) / 1e6
	maxMs := float64(p.maxFrame) / 1e6
	frameCol := goodCol
	if lastMs > profilerBudgetFrameMs {
		frameCol = badCol
	} else if lastMs > profilerBudgetFrameMs*0.5 {
		frameCol = warnCol
	}
	frameLine := fmt.Sprintf("Frame: %.2fms (avg %.2f / max %.2f)", lastMs, avgMs, maxMs)
	c.DrawTextMono(x, Px(y), frameLine, 10, frameCol)
	y += lineH + gap

	// Мини-график времени кадра (спарклайн-столбики)
	graphRect := render.Rect{
		X: box.X + innerPad,
		Y: y,
		W: box.W - innerPad*2,
		H: graphH,
	}
	c.Canvas.FillRoundedRect(graphRect, c.ScaleF(3), render.RGBA(22, 28, 44, 220))
	c.drawProfilerGraph(graphRect, goodCol, warnCol, badCol, mutedCol)
	y += graphH + gap

	// Аллокации в секунду
	allocLine := fmt.Sprintf("Alloc: %s/s (%s/s)", formatProfilerCount(p.allocsPerSec), formatProfilerBytes(p.allocBytesPerSec))
	c.DrawTextMono(x, Px(y), allocLine, 10, textCol)
	y += lineH

	// Память и горутины
	memLine := fmt.Sprintf("Heap: %s   G: %d", formatProfilerBytes(p.heapAlloc), p.numGoroutine)
	c.DrawTextMono(x, Px(y), memLine, 10, mutedCol)
	y += lineH

	// DirtyRect, StaticBlit, DPI
	dirtyPct := 0.0
	if cw*ch > 0 && len(c.lastDirtyRects) > 0 {
		u := c.lastDirtyRects[0]
		for _, r := range c.lastDirtyRects[1:] {
			u = u.Union(r)
		}
		dirtyPct = float64(u.W*u.H) * 100.0 / float64(cw*ch)
	}
	blitFlag := "no"
	if c.LastFrameStaticBlitted() {
		blitFlag = "yes"
	}
	infoLine := fmt.Sprintf("Dirty:%4.1f%% Blit:%s DPI:%.2fx", dirtyPct, blitFlag, c.DpiScale)
	c.DrawTextMono(x, Px(y), infoLine, 10, mutedCol)
	y += lineH

	// Адрес pprof, если запущен
	if pprofAddr != "" {
		c.DrawTextMono(x, Px(y), "pprof: "+pprofAddr, 10, c.Theme.Accent)
	}
}

func (c *Context) drawProfilerGraph(r render.Rect, goodCol, warnCol, badCol, lineCol render.Color) {
	if r.W <= 4 || r.H <= 4 {
		return
	}
	p := &c.profiler
	// Верхняя шкала графика — минимум 20 мс, адаптируется под пики.
	maxScaleMs := 20.0
	if ms := float64(p.maxFrame) / 1e6; ms > maxScaleMs {
		maxScaleMs = ms * 1.15
	}

	// Линия бюджета 16.6 мс (60 FPS)
	budgetRatio := profilerBudgetFrameMs / maxScaleMs
	if budgetRatio > 0 && budgetRatio < 1 {
		by := r.Y + r.H - int(float64(r.H)*budgetRatio)
		c.Canvas.DrawLine(float32(r.X+2), float32(by), float32(r.X+r.W-2), float32(by), 1.0, lineCol.WithAlpha(110))
	}

	if p.histCount == 0 {
		return
	}
	innerW := r.W - 4
	barW := float32(innerW) / float32(profilerHistoryCap)
	startIdx := (p.histHead - p.histCount + profilerHistoryCap) % profilerHistoryCap
	offsetSlots := profilerHistoryCap - p.histCount

	for i := 0; i < p.histCount; i++ {
		idx := (startIdx + i) % profilerHistoryCap
		ms := float64(p.frameDurations[idx]) / 1e6
		ratio := ms / maxScaleMs
		if ratio > 1 {
			ratio = 1
		}
		bh := int(float64(r.H-2) * ratio)
		if bh < 1 {
			bh = 1
		}
		col := goodCol
		if ms > profilerBudgetFrameMs {
			col = badCol
		} else if ms > profilerBudgetFrameMs*0.5 {
			col = warnCol
		}
		bx := r.X + 2 + int(float32(offsetSlots+i)*barW)
		bw := int(barW)
		if bw < 1 {
			bw = 1
		}
		c.Canvas.FillRect(render.Rect{
			X: bx,
			Y: r.Y + r.H - 1 - bh,
			W: bw,
			H: bh,
		}, col.WithAlpha(210))
	}
}

func formatProfilerCount(v float64) string {
	switch {
	case v >= 1e6:
		return fmt.Sprintf("%.1fM", v/1e6)
	case v >= 1e3:
		return fmt.Sprintf("%.1fk", v/1e3)
	default:
		return fmt.Sprintf("%.0f", v)
	}
}

func formatProfilerBytes(b uint64) string {
	const (
		kb = 1024
		mb = 1024 * kb
		gb = 1024 * mb
	)
	switch {
	case b >= gb:
		return fmt.Sprintf("%.1f GB", float64(b)/float64(gb))
	case b >= mb:
		return fmt.Sprintf("%.1f MB", float64(b)/float64(mb))
	case b >= kb:
		return fmt.Sprintf("%.0f KB", float64(b)/float64(kb))
	default:
		return fmt.Sprintf("%d B", b)
	}
}
