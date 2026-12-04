package anyui

import (
	"context"
	"errors"
	"net"
	"net/http"
	"net/http/pprof"
	"sync"
	"time"

	"github.com/kirpicheff/anyui/ui"
)

// ProfilerConfig задаёт параметры встроенного профилировщика UI и HTTP-эндпоинта pprof.
// Горячая клавиша переключения HUD-оверлея (по умолчанию KeyF12) активна только при
// переданном Config.Profiler != nil, чтобы в релизных сборках пользователь не открывал оверлей случайно.
type ProfilerConfig struct {
	Overlay       bool   // Открыть HUD-оверлей профилировщика сразу при старте окна.
	ToggleKey     Key    // Горячая клавиша переключения оверлея (0 = KeyF12).
	DisableHotkey bool   // Отключить переключение оверлея по горячей клавише.
	PprofAddr     string // Адрес встроенного HTTP-сервера pprof (например, "127.0.0.1:6060"); пусто = выключен.
}

// ProfilerStats содержит снимок метрик производительности рендера UI.
type ProfilerStats struct {
	FPS              float64       // Частота отрисованных кадров за последнюю секунду (в простое 0).
	FrameTime        time.Duration // Длительность последнего отрисованного кадра.
	AvgFrameTime     time.Duration // Средняя длительность кадра за скользящее окно истории.
	MaxFrameTime     time.Duration // Пиковая длительность кадра за скользящее окно истории.
	AllocsPerSec     float64       // Среднее число аллокаций в секунду.
	AllocBytesPerSec uint64        // Объём аллоцированной памяти в байтах в секунду.
	HeapAlloc        uint64        // Текущий объём живых объектов в куче (байт).
	NumGoroutine     int           // Текущее число горутин.
	FramesTotal      uint64        // Общее число отрисованных кадров с момента включения профилировщика.
}

type pprofServerState struct {
	mu   sync.Mutex
	srv  *http.Server
	addr string
}

func newPprofMux() *http.ServeMux {
	mux := http.NewServeMux()
	mux.HandleFunc("/debug/pprof/", pprof.Index)
	mux.HandleFunc("/debug/pprof/cmdline", pprof.Cmdline)
	mux.HandleFunc("/debug/pprof/profile", pprof.Profile)
	mux.HandleFunc("/debug/pprof/symbol", pprof.Symbol)
	mux.HandleFunc("/debug/pprof/trace", pprof.Trace)
	return mux
}

// StartPprof запускает выделенный HTTP-сервер pprof на указанном адресе (например, "127.0.0.1:6060" или "127.0.0.1:0")
// и возвращает фактический адрес прослушивания. Если сервер уже запущен, возвращает ошибку.
func (a *App) StartPprof(addr string) (string, error) {
	if a == nil {
		return "", errors.New("приложение не инициализировано")
	}
	if addr == "" {
		addr = "127.0.0.1:6060"
	}

	a.pprof.mu.Lock()
	defer a.pprof.mu.Unlock()

	if a.pprof.srv != nil {
		return a.pprof.addr, errors.New("pprof-сервер уже запущен")
	}

	ln, err := net.Listen("tcp", addr)
	if err != nil {
		return "", err
	}

	srv := &http.Server{
		Handler:           newPprofMux(),
		ReadHeaderTimeout: 5 * time.Second,
	}
	actualAddr := ln.Addr().String()
	a.pprof.srv = srv
	a.pprof.addr = actualAddr

	go func() {
		_ = srv.Serve(ln)
	}()

	return actualAddr, nil
}

// StopPprof корректно останавливает встроенный HTTP-сервер pprof, если он был запущен.
func (a *App) StopPprof() error {
	if a == nil {
		return nil
	}
	a.pprof.mu.Lock()
	srv := a.pprof.srv
	a.pprof.srv = nil
	a.pprof.addr = ""
	a.pprof.mu.Unlock()

	if srv == nil {
		return nil
	}
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	return srv.Shutdown(ctx)
}

// PprofAddr возвращает фактический адрес запущенного встроенного pprof-сервера или пустую строку, если он выключен.
func (a *App) PprofAddr() string {
	if a == nil {
		return ""
	}
	a.pprof.mu.Lock()
	defer a.pprof.mu.Unlock()
	return a.pprof.addr
}

func applyProfilerConfig(ctx *ui.Context, cfg *ProfilerConfig, app *App) {
	if ctx == nil || cfg == nil {
		return
	}
	var addrFn func() string
	if app != nil {
		addrFn = app.PprofAddr
	}
	ctx.ConfigureProfiler(cfg.Overlay, cfg.ToggleKey, cfg.DisableHotkey, addrFn)
}

func toProfilerStats(s ui.ProfilerStats) ProfilerStats {
	return ProfilerStats{
		FPS:              s.FPS,
		FrameTime:        s.FrameTime,
		AvgFrameTime:     s.AvgFrameTime,
		MaxFrameTime:     s.MaxFrameTime,
		AllocsPerSec:     s.AllocsPerSec,
		AllocBytesPerSec: s.AllocBytesPerSec,
		HeapAlloc:        s.HeapAlloc,
		NumGoroutine:     s.NumGoroutine,
		FramesTotal:      s.FramesTotal,
	}
}

// SetProfilerOverlay включает или выключает HUD-оверлей профилировщика для данного окна.
func (w *Window) SetProfilerOverlay(enabled bool) {
	if w == nil || w.ctx == nil {
		return
	}
	w.ctx.SetProfilerOverlay(enabled)
	w.Invalidate()
}

// ProfilerOverlay возвращает true, если HUD-оверлей профилировщика сейчас включён для данного окна.
func (w *Window) ProfilerOverlay() bool {
	if w == nil || w.ctx == nil {
		return false
	}
	return w.ctx.ProfilerOverlay()
}

// ProfilerStats возвращает снимок метрик производительности рендера для данного окна.
func (w *Window) ProfilerStats() ProfilerStats {
	if w == nil || w.ctx == nil {
		return ProfilerStats{}
	}
	return toProfilerStats(w.ctx.ProfilerStats())
}

// SetProfilerOverlay включает или выключает HUD-оверлей профилировщика для текущего окна.
func (u *UI) SetProfilerOverlay(enabled bool) {
	if u == nil || u.ctx == nil {
		return
	}
	u.ctx.SetProfilerOverlay(enabled)
}

// ProfilerOverlay возвращает true, если HUD-оверлей профилировщика сейчас включён.
func (u *UI) ProfilerOverlay() bool {
	if u == nil || u.ctx == nil {
		return false
	}
	return u.ctx.ProfilerOverlay()
}

// ProfilerStats возвращает снимок метрик производительности рендера для текущего окна.
func (u *UI) ProfilerStats() ProfilerStats {
	if u == nil || u.ctx == nil {
		return ProfilerStats{}
	}
	return toProfilerStats(u.ctx.ProfilerStats())
}

