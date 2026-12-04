package anyui

import (
	"bytes"
	"io"
	"net/http"
	"testing"
	"time"
)

func newProfilerTestHeadless(t *testing.T, profCfg *ProfilerConfig) *Headless {
	t.Helper()
	reg, bold, mono := DefaultTestFonts()
	h, err := NewHeadless(Config{
		Width:       640,
		Height:      400,
		FontRegular: reg,
		FontBold:    bold,
		FontMono:    mono,
		Profiler:    profCfg,
	}, func(u *UI) {
		u.Label("Тест профилировщика")
	})
	if err != nil {
		t.Fatalf("NewHeadless: %v", err)
	}
	return h
}

func TestProfilerHotkeyDisabledByDefaultWithoutConfig(t *testing.T) {
	h := newProfilerTestHeadless(t, nil)
	h.Step()

	if h.Window().ProfilerOverlay() {
		t.Fatalf("оверлей профилировщика не должен быть активен по умолчанию")
	}

	h.InjectKey(KeyF12, Modifiers{})
	h.Step()

	if h.Window().ProfilerOverlay() {
		t.Fatalf("F12 не должна включать оверлей при Config.Profiler == nil")
	}
}

func TestProfilerHotkeyToggleAndRender(t *testing.T) {
	h := newProfilerTestHeadless(t, &ProfilerConfig{})
	h.Step()

	before := append([]byte(nil), h.platWin.lastPixels...)

	// Нажатие F12 включает HUD-оверлей
	h.InjectKey(KeyF12, Modifiers{})
	h.Step()
	if !h.Window().ProfilerOverlay() {
		t.Fatalf("ожидалось включение оверлея профилировщика по F12")
	}
	withOverlay := append([]byte(nil), h.platWin.lastPixels...)
	if bytes.Equal(before, withOverlay) {
		t.Fatalf("ожидалось изменение пикселей буфера при отображении HUD-оверлея")
	}

	// Повторное нажатие F12 скрывает HUD-оверлей
	h.InjectKey(KeyF12, Modifiers{})
	h.Step()
	if h.Window().ProfilerOverlay() {
		t.Fatalf("ожидалось скрытие оверлея профилировщика по повторному F12")
	}
}

func TestProfilerDisableHotkeyFlag(t *testing.T) {
	h := newProfilerTestHeadless(t, &ProfilerConfig{
		DisableHotkey: true,
	})
	h.Step()

	h.InjectKey(KeyF12, Modifiers{})
	h.Step()
	if h.Window().ProfilerOverlay() {
		t.Fatalf("при DisableHotkey=true клавиша F12 не должна открывать оверлей")
	}

	h.Window().SetProfilerOverlay(true)
	h.Step()
	if !h.Window().ProfilerOverlay() {
		t.Fatalf("программный SetProfilerOverlay(true) должен включать оверлей")
	}
}

func TestProfilerStatsAndDPI(t *testing.T) {
	h := newProfilerTestHeadless(t, &ProfilerConfig{
		Overlay: true,
	})

	for i := 0; i < 10; i++ {
		h.AdvanceTime(16 * time.Millisecond)
		h.Step()
	}

	// Перематываем время на >500мс, чтобы сработал повторный замер памяти и расчёт AllocsPerSec
	h.AdvanceTime(600 * time.Millisecond)
	h.Step()

	st := h.Window().ProfilerStats()
	if st.FramesTotal < 11 {
		t.Fatalf("ожидалось не менее 11 учтённых кадров, получено %d", st.FramesTotal)
	}
	if st.FPS <= 0 {
		t.Fatalf("ожидался положительный FPS, получено %.2f", st.FPS)
	}
	if st.HeapAlloc == 0 || st.NumGoroutine <= 0 {
		t.Fatalf("ожидались ненулевые метрики памяти и горутин: HeapAlloc=%d NumGoroutine=%d", st.HeapAlloc, st.NumGoroutine)
	}

	// Проверка рендера HUD на разных масштабах DPI без паник
	for _, scale := range []float32{1.0, 1.5, 2.0} {
		h.SetScale(scale)
		h.Step()
	}
}

func TestAppPprofLifecycle(t *testing.T) {
	app := NewApp(Config{Title: "PprofTest"})

	if app.PprofAddr() != "" {
		t.Fatalf("до запуска PprofAddr должен быть пустым")
	}

	addr, err := app.StartPprof("127.0.0.1:0")
	if err != nil {
		t.Fatalf("StartPprof: %v", err)
	}
	if addr == "" || app.PprofAddr() != addr {
		t.Fatalf("некорректный адрес pprof: addr=%q PprofAddr=%q", addr, app.PprofAddr())
	}

	// Повторный запуск должен возвращать ошибку
	if _, err := app.StartPprof("127.0.0.1:0"); err == nil {
		t.Fatalf("повторный StartPprof должен возвращать ошибку")
	}

	client := &http.Client{Timeout: 2 * time.Second}
	resp, err := client.Get("http://" + addr + "/debug/pprof/")
	if err != nil {
		t.Fatalf("GET /debug/pprof/: %v", err)
	}
	body, _ := io.ReadAll(resp.Body)
	_ = resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("ожидался статус 200, получен %d", resp.StatusCode)
	}
	if !bytes.Contains(body, []byte("goroutine")) {
		t.Fatalf("ответ /debug/pprof/ не содержит ожидаемого содержимого")
	}

	if err := app.StopPprof(); err != nil {
		t.Fatalf("StopPprof: %v", err)
	}
	if app.PprofAddr() != "" {
		t.Fatalf("после StopPprof адрес должен быть пустым, получено %q", app.PprofAddr())
	}
}

