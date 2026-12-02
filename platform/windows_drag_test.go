//go:build windows

package platform

import (
	"runtime"
	"testing"
	"unsafe"
)

func TestGUIThreadInfoLayout(t *testing.T) {
	got := unsafe.Sizeof(guiThreadInfo{})
	var want uintptr = 48
	if unsafe.Sizeof(uintptr(0)) == 8 {
		want = 72
	}
	if got != want {
		t.Fatalf("размер guiThreadInfo = %d, ожидалось %d", got, want)
	}

	// Проверяем, что WinAPI принимает структуру с таким cbSize без ошибки.
	gti := guiThreadInfo{cbSize: uint32(got)}
	procGetGUIThreadInfo.Call(0, uintptr(unsafe.Pointer(&gti)))
	runtime.KeepAlive(&gti)
}

func TestIsOLEDragClassName(t *testing.T) {
	cases := []struct {
		name string
		want bool
	}{
		{"CLIPBRDWNDCLASS", true},
		{"OleMainThreadWndClass", true},
		{"CabinetWClass", false},
		{"Chrome_WidgetWin_1", false},
		{"Edit", false},
		{"", false},
	}
	for _, tc := range cases {
		if got := isOLEDragClassName(tc.name); got != tc.want {
			t.Errorf("isOLEDragClassName(%q) = %v, ожидалось %v", tc.name, got, tc.want)
		}
	}
	if isOLEDragCaptureWindow(0) {
		t.Error("isOLEDragCaptureWindow(0) должен возвращать false")
	}
}

func TestCancelElevatedDrag(t *testing.T) {
	var events []Event
	w := &win32Window{
		externalDragActive: true,
		handler: func(e Event) {
			events = append(events, e)
		},
	}

	w.cancelElevatedDrag()
	if w.externalDragActive {
		t.Fatal("externalDragActive должен быть сброшен в false")
	}
	if len(events) != 1 || events[0].Type != EventDragLeave {
		t.Fatalf("ожидалось одно событие EventDragLeave, получено: %+v", events)
	}

	// Повторный вызов не должен отправлять дублирующий EventDragLeave.
	w.cancelElevatedDrag()
	if len(events) != 1 {
		t.Fatalf("повторный cancelElevatedDrag не должен отправлять события, получено: %d", len(events))
	}
}

