//go:build linux

package platform

import (
	"encoding/binary"
	"math"
	"testing"

	"github.com/jezek/xgb/xproto"
	"golang.org/x/sys/unix"
)

func TestDetectLinuxBackend(t *testing.T) {
	cases := []struct {
		name string
		env  map[string]string
		want linuxBackend
	}{
		{
			name: "wayland_display",
			env:  map[string]string{"WAYLAND_DISPLAY": "wayland-0", "DISPLAY": ":0"},
			want: linuxBackendWayland,
		},
		{
			name: "x11_only",
			env:  map[string]string{"DISPLAY": ":0"},
			want: linuxBackendX11,
		},
		{
			name: "override_x11",
			env:  map[string]string{"WAYLAND_DISPLAY": "wayland-0", "ANYUI_BACKEND": "x11"},
			want: linuxBackendX11,
		},
		{
			name: "override_wayland",
			env:  map[string]string{"ANYUI_BACKEND": "wayland"},
			want: linuxBackendWayland,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got := detectLinuxBackend(func(k string) string { return tc.env[k] })
			if got != tc.want {
				t.Fatalf("detectLinuxBackend() = %v, want %v", got, tc.want)
			}
		})
	}
}

func TestWaylandWireWriterReader(t *testing.T) {
	var w wlWriter
	w.uint32(42)
	w.int32(-17)
	w.fixed(12.5)
	w.string("hello")
	w.string("")
	w.array([]byte{1, 2, 3, 4, 5})

	r := wlReader{data: w.bytes()}
	u, ok := r.uint32()
	if !ok || u != 42 {
		t.Fatalf("uint32 = %d (%v), want 42", u, ok)
	}
	i, ok := r.int32()
	if !ok || i != -17 {
		t.Fatalf("int32 = %d (%v), want -17", i, ok)
	}
	fx, ok := r.fixed()
	if !ok || math.Abs(fx-12.5) > 0.01 {
		t.Fatalf("fixed = %v (%v), want 12.5", fx, ok)
	}
	s1, ok := r.string()
	if !ok || s1 != "hello" {
		t.Fatalf("string1 = %q (%v), want hello", s1, ok)
	}
	s2, ok := r.string()
	if !ok || s2 != "" {
		t.Fatalf("string2 = %q (%v), want empty", s2, ok)
	}
	arr, ok := r.array()
	if !ok || len(arr) != 5 || arr[4] != 5 {
		t.Fatalf("array = %v (%v), want [1 2 3 4 5]", arr, ok)
	}
}

func TestParseXKBKeymapAndTranslate(t *testing.T) {
	sample := `
xkb_keymap {
xkb_keycodes "evdev" {
    <AD01> = 24;
};
xkb_symbols "pc+us+ru:2" {
    key <AD01> { [ q, Q ], [ Cyrillic_shorti, Cyrillic_SHORTI ] };
};
};
`
	km := parseXKBKeymap(sample)
	if km == nil {
		t.Fatal("parseXKBKeymap returned nil")
	}

	// evdev keycode 24 - 8 = 16 ('Q')
	vk, ch := translateEvdevKey(16, Modifiers{}, false, 0, km)
	if vk != 'Q' || ch != 'q' {
		t.Fatalf("group 0 lower: vk=%X ch=%q, want 'Q' 'q'", vk, ch)
	}

	_, chShift := translateEvdevKey(16, Modifiers{Shift: true}, false, 0, km)
	if chShift != 'Q' {
		t.Fatalf("group 0 shift: ch=%q, want 'Q'", chShift)
	}

	_, chRu := translateEvdevKey(16, Modifiers{}, false, 1, km)
	if chRu != 'й' {
		t.Fatalf("group 1 lower: ch=%q, want 'й'", chRu)
	}

	_, chRuCaps := translateEvdevKey(16, Modifiers{}, true, 1, km)
	if chRuCaps != 'Й' {
		t.Fatalf("group 1 caps: ch=%q, want 'Й'", chRuCaps)
	}
}

func TestWaylandCursorShapeAndHitTest(t *testing.T) {
	if got := waylandCursorShape(CursorHand); got != 4 {
		t.Fatalf("CursorHand = %d, want 4", got)
	}
	if got := waylandCursorShape(CursorIBeam); got != 9 {
		t.Fatalf("CursorIBeam = %d, want 9", got)
	}
	if got := hitTestToXDGRegionEdge(HitBottomRight); got != 10 {
		t.Fatalf("HitBottomRight = %d, want 10", got)
	}
}

func TestPickTextMIME(t *testing.T) {
	got := pickTextMIME([]string{"text/plain", "text/plain;charset=utf-8"})
	if got != "text/plain;charset=utf-8" {
		t.Fatalf("pickTextMIME = %q, want text/plain;charset=utf-8", got)
	}
	if empty := pickTextMIME([]string{"image/png"}); empty != "" {
		t.Fatalf("expected empty string, got %q", empty)
	}
}

func TestRGBAToSNIPixmapAndDBusMenu(t *testing.T) {
	rgba := []byte{0x11, 0x22, 0x33, 0xFF} // R=11, G=22, B=33, A=FF
	pix := rgbaToSNIPixmap(rgba, 1, 1)
	if pix.Width != 1 || pix.Height != 1 || len(pix.Data) != 4 {
		t.Fatalf("unexpected pixmap dimensions: %+v", pix)
	}
	// Ожидается ARGB32 big-endian: A, R, G, B
	if pix.Data[0] != 0xFF || pix.Data[1] != 0x11 || pix.Data[2] != 0x22 || pix.Data[3] != 0x33 {
		t.Fatalf("unexpected ARGB bytes: % X", pix.Data)
	}

	props := buildDBusMenuProps(TrayMenuItem{Label: "Открыть", Checked: true})
	if props["label"].Value() != "Открыть" {
		t.Fatalf("unexpected label: %v", props["label"].Value())
	}
	if props["toggle-state"].Value() != int32(1) {
		t.Fatalf("unexpected toggle-state: %v", props["toggle-state"].Value())
	}
}

// compile-time проверка, что waylandWindow реализует WindowActivator.
var _ WindowActivator = (*waylandWindow)(nil)

type testWLMsg struct {
	objID   uint32
	opcode  uint16
	payload []byte
}

func newTestWaylandPair(t *testing.T) (*wlConn, int) {
	t.Helper()
	fds, err := unix.Socketpair(unix.AF_UNIX, unix.SOCK_STREAM|unix.SOCK_CLOEXEC, 0)
	if err != nil {
		t.Fatalf("Socketpair: %v", err)
	}
	var pipeFDs [2]int
	if err := unix.Pipe2(pipeFDs[:], unix.O_NONBLOCK|unix.O_CLOEXEC); err != nil {
		_ = unix.Close(fds[0])
		_ = unix.Close(fds[1])
		t.Fatalf("Pipe2: %v", err)
	}
	conn := &wlConn{
		fd:       fds[0],
		nextID:   100,
		handlers: make(map[uint32]wlEventHandler),
		globals:  make(map[string]wlGlobal),
		readBuf:  make([]byte, 0, 4096),
		wakeR:    pipeFDs[0],
		wakeW:    pipeFDs[1],
	}
	t.Cleanup(func() {
		conn.Close()
		_ = unix.Close(fds[1])
	})
	return conn, fds[1]
}

func readAllServerWLMsgs(t *testing.T, serverFD int) []testWLMsg {
	t.Helper()
	var raw []byte
	buf := make([]byte, 4096)
	for {
		n, _, _, _, err := unix.Recvmsg(serverFD, buf, nil, unix.MSG_DONTWAIT)
		if err != nil {
			if err == unix.EAGAIN || err == unix.EWOULDBLOCK {
				break
			}
			t.Fatalf("Recvmsg: %v", err)
		}
		if n == 0 {
			break
		}
		raw = append(raw, buf[:n]...)
	}
	var out []testWLMsg
	for len(raw) >= 8 {
		objID := binary.LittleEndian.Uint32(raw[0:4])
		sizeOp := binary.LittleEndian.Uint32(raw[4:8])
		msgSize := int(sizeOp >> 16)
		opcode := uint16(sizeOp & 0xFFFF)
		if msgSize < 8 || len(raw) < msgSize {
			t.Fatalf("обрезанное сообщение Wayland: size=%d len=%d", msgSize, len(raw))
		}
		payload := make([]byte, msgSize-8)
		copy(payload, raw[8:msgSize])
		out = append(out, testWLMsg{objID: objID, opcode: opcode, payload: payload})
		raw = raw[msgSize:]
	}
	return out
}

func sendServerWLEvent(t *testing.T, serverFD int, objID uint32, opcode uint16, payload []byte) {
	t.Helper()
	totalLen := 8 + len(payload)
	pkt := make([]byte, totalLen)
	binary.LittleEndian.PutUint32(pkt[0:4], objID)
	binary.LittleEndian.PutUint32(pkt[4:8], (uint32(totalLen)<<16)|uint32(opcode))
	copy(pkt[8:], payload)
	if _, err := unix.Write(serverFD, pkt); err != nil {
		t.Fatalf("Write server event: %v", err)
	}
}

func TestWaylandXDGActivation(t *testing.T) {
	conn, serverFD := newTestWaylandPair(t)
	disp := &wlDisplay{
		conn:         conn,
		xdgWmBaseID:  10,
		activationID: 20,
		windows:      make(map[uint32]*waylandWindow),
	}
	w := &waylandWindow{
		disp:         disp,
		surfaceID:    30,
		xdgSurfaceID: 31,
		toplevelID:   32,
	}
	w.configured.Store(true)

	// Последовательный вызов Show + Restore + BringToFront (сценарий клика по трею)
	// должен отправить ровно один запрос токена активации.
	w.Show()
	w.Restore()
	w.BringToFront()

	msgs := readAllServerWLMsgs(t, serverFD)
	if len(msgs) != 3 {
		t.Fatalf("получено %d сообщений, ожидалось 3 (get_activation_token, set_app_id, commit): %+v", len(msgs), msgs)
	}
	if msgs[0].objID != disp.activationID || msgs[0].opcode != xdgActivationGetToken {
		t.Fatalf("msg[0] = (%d, %d), ожидалось (%d, %d)", msgs[0].objID, msgs[0].opcode, disp.activationID, xdgActivationGetToken)
	}
	r := wlReader{data: msgs[0].payload}
	tokenID, ok := r.uint32()
	if !ok || tokenID == 0 {
		t.Fatalf("некорректный tokenID: %d (%v)", tokenID, ok)
	}
	if msgs[1].objID != tokenID || msgs[1].opcode != xdgActivationTokenSetAppID {
		t.Fatalf("msg[1] = (%d, %d), ожидалось set_app_id для токена %d", msgs[1].objID, msgs[1].opcode, tokenID)
	}
	if msgs[2].objID != tokenID || msgs[2].opcode != xdgActivationTokenCommit {
		t.Fatalf("msg[2] = (%d, %d), ожидалось commit для токена %d", msgs[2].objID, msgs[2].opcode, tokenID)
	}

	// Композитор возвращает токен через xdg_activation_token_v1.done
	var dw wlWriter
	dw.string("gnome-token-42")
	sendServerWLEvent(t, serverFD, tokenID, xdgActivationTokenEventDone, dw.bytes())

	if err := conn.readAndDispatch(false); err != nil {
		t.Fatalf("readAndDispatch: %v", err)
	}
	if w.activationPending.Load() {
		t.Fatal("activationPending должен сброситься после done")
	}

	reply := readAllServerWLMsgs(t, serverFD)
	if len(reply) != 2 {
		t.Fatalf("получено %d ответных сообщений, ожидалось 2 (destroy, activate): %+v", len(reply), reply)
	}
	if reply[0].objID != tokenID || reply[0].opcode != xdgActivationTokenDestroy {
		t.Fatalf("reply[0] = (%d, %d), ожидалось destroy токена %d", reply[0].objID, reply[0].opcode, tokenID)
	}
	if reply[1].objID != disp.activationID || reply[1].opcode != xdgActivationActivate {
		t.Fatalf("reply[1] = (%d, %d), ожидалось activate на %d", reply[1].objID, reply[1].opcode, disp.activationID)
	}
	ar := wlReader{data: reply[1].payload}
	gotToken, ok1 := ar.string()
	gotSurf, ok2 := ar.uint32()
	if !ok1 || !ok2 || gotToken != "gnome-token-42" || gotSurf != w.surfaceID {
		t.Fatalf("activate(%q, %d), ожидалось (%q, %d)", gotToken, gotSurf, "gnome-token-42", w.surfaceID)
	}
}

func TestWaylandHideShowRemap(t *testing.T) {
	conn, serverFD := newTestWaylandPair(t)
	disp := &wlDisplay{
		conn:         conn,
		xdgWmBaseID:  10,
		activationID: 20,
		windows:      make(map[uint32]*waylandWindow),
	}
	w := &waylandWindow{
		disp:         disp,
		surfaceID:    30,
		xdgSurfaceID: 31,
		toplevelID:   32,
		csdTitle:     "Test Window",
	}
	w.configured.Store(true)
	w.framePending.Store(true)

	w.Hide()
	if !w.hidden.Load() || w.configured.Load() || w.framePending.Load() {
		t.Fatalf("после Hide(): hidden=%v configured=%v framePending=%v", w.hidden.Load(), w.configured.Load(), w.framePending.Load())
	}
	if w.currentToplevelID() != 0 || w.currentXDGSurfaceID() != 0 {
		t.Fatalf("role-объекты должны быть уничтожены после Hide(): xdg=%d top=%d", w.currentXDGSurfaceID(), w.currentToplevelID())
	}
	hideMsgs := readAllServerWLMsgs(t, serverFD)
	if len(hideMsgs) < 4 {
		t.Fatalf("ожидались attach(0), commit, toplevel.destroy, xdg_surface.destroy, получено: %+v", hideMsgs)
	}

	w.Show()
	if w.hidden.Load() {
		t.Fatal("после Show() флаг hidden должен быть false")
	}
	if !w.pendingActivate.Load() {
		t.Fatal("после Show() после Hide() должен быть выставлен pendingActivate")
	}
	if w.currentToplevelID() == 0 || w.currentXDGSurfaceID() == 0 {
		t.Fatal("после Show() role-объекты должны быть пересозданы")
	}
	showMsgs := readAllServerWLMsgs(t, serverFD)
	var hasGetXdg, hasGetTop, hasCommit bool
	for _, m := range showMsgs {
		if m.objID == disp.xdgWmBaseID && m.opcode == xdgWmBaseGetXdgSurface {
			hasGetXdg = true
		}
		if m.objID == w.currentXDGSurfaceID() && m.opcode == xdgSurfaceGetToplevel {
			hasGetTop = true
		}
		if m.objID == w.surfaceID && m.opcode == wlSurfaceCommit {
			hasCommit = true
		}
	}
	if !hasGetXdg || !hasGetTop || !hasCommit {
		t.Fatalf("при Show() не отправлена цепочка remap: get_xdg=%v get_top=%v commit=%v", hasGetXdg, hasGetTop, hasCommit)
	}
}

func TestWaylandKeyboardScanCodeX11Offset(t *testing.T) {
	disp := &wlDisplay{
		windows: make(map[uint32]*waylandWindow),
	}
	var got []Event
	w := &waylandWindow{
		disp:      disp,
		surfaceID: 42,
		handler: func(ev Event) {
			got = append(got, ev)
		},
	}
	disp.windows[w.surfaceID] = w

	seat := &wlSeatState{
		disp:              disp,
		keyboardSurfaceID: w.surfaceID,
		repeatRate:        0, // отключаем фоновый автоповтор в тесте
		repeatDelay:       0,
	}

	// Клавиша 'P': evdev keycode 25 -> X11/XKB keycode 33 (25 + 8).
	var down wlWriter
	down.uint32(1)  // serial
	down.uint32(10) // time
	down.uint32(25) // evdev KEY_P
	down.uint32(1)  // pressed
	seat.handleKeyboardEvent(wlEvent{Opcode: wlKeyboardEventKey, Payload: down.bytes()})

	var up wlWriter
	up.uint32(2)  // serial
	up.uint32(20) // time
	up.uint32(25) // evdev KEY_P
	up.uint32(0)  // released
	seat.handleKeyboardEvent(wlEvent{Opcode: wlKeyboardEventKey, Payload: up.bytes()})

	var keyDown, keyUp *Event
	for i := range got {
		switch got[i].Type {
		case EventKeyDown:
			keyDown = &got[i]
		case EventKeyUp:
			keyUp = &got[i]
		}
	}
	if keyDown == nil || keyUp == nil {
		t.Fatalf("ожидались EventKeyDown и EventKeyUp, получено: %+v", got)
	}
	if keyDown.KeyCode != 'P' || keyDown.ScanCode != 33 {
		t.Fatalf("KeyDown: KeyCode=%X ScanCode=%d, ожидалось 'P' и 33", keyDown.KeyCode, keyDown.ScanCode)
	}
	if keyUp.KeyCode != 'P' || keyUp.ScanCode != 33 {
		t.Fatalf("KeyUp: KeyCode=%X ScanCode=%d, ожидалось 'P' и 33", keyUp.KeyCode, keyUp.ScanCode)
	}
}

func TestParseXKBKeymapMultilineGNOME(t *testing.T) {
	// Формат многострочного XKB keymap, который отдаёт GNOME Mutter / libxkbcommon.
	sample := `
xkb_keymap {
xkb_keycodes "evdev+aliases(qwerty)" {
    <AD01> = 24;
    <AD11> = 34;
    <AD12> = 35;
    <AC10> = 47;
    <AC11> = 48;
    <TLDE> = 49;
    <AB08> = 59;
    <AB09> = 60;
    <AE03> = 12;
    alias <LatQ> = <AD01>;
};
xkb_symbols "pc+us+ru:2+inet(evdev)" {
    name[group1]="English (US)";
    name[group2]="Russian";
    indicator "Caps Lock" {
        !allowExplicit;
    };

    key   <LatQ> {
        type= "ALPHABETIC",
        symbols[1]= [               q,               Q ],
        symbols[2]= [ Cyrillic_shorti, Cyrillic_SHORTI ]
    };
    key	<AD11> {
        type[group1]= "FOUR_LEVEL",
        type[group2]= "ALPHABETIC",
        symbols[Group1]= [     bracketleft,       braceleft ],
        symbols[Group2]= [     Cyrillic_ha,     Cyrillic_HA ]
    };
    key <AD12> {
        symbols[Group1]= [    bracketright,      braceright ],
        symbols[Group2]= [ Cyrillic_hardsign, Cyrillic_HARDSIGN ]
    };
    key <AC10> {
        symbols[Group1]= [       semicolon,           colon ],
        symbols[Group2]= [    Cyrillic_zhe,    Cyrillic_ZHE ]
    };
    key <AC11> {
        symbols[Group1]= [      apostrophe,        quotedbl ],
        symbols[Group2]= [      Cyrillic_e,      Cyrillic_E ]
    };
    key <TLDE> {
        symbols[Group1]= [           grave,      asciitilde ],
        symbols[Group2]= [     Cyrillic_io,     Cyrillic_IO ]
    };
    key <AB08> {
        symbols[Group1]= [           comma,            less ],
        symbols[Group2]= [     Cyrillic_be,     Cyrillic_BE ]
    };
    key <AB09> {
        symbols[Group1]= [          period,         greater ],
        symbols[Group2]= [     Cyrillic_yu,     Cyrillic_YU ]
    };
    key <AE03> {
        symbols[Group1]= [               3,      numbersign ],
        symbols[Group2]= [               3,      numerosign ]
    };
};
};
`
	km := parseXKBKeymap(sample)
	if km == nil {
		t.Fatal("parseXKBKeymap вернул nil для многострочного keymap GNOME")
	}

	checks := []struct {
		evdev  uint32
		group  uint32
		shift  bool
		wantVK uint32
		wantCh rune
	}{
		{16, 0, false, 'Q', 'q'},
		{16, 1, false, 'Q', 'й'},
		{26, 1, false, 0xDB, 'х'},
		{26, 1, true, 0xDB, 'Х'},
		{27, 1, false, 0xDD, 'ъ'},
		{39, 1, false, 0xBA, 'ж'},
		{40, 1, false, 0xDE, 'э'},
		{41, 1, false, 0xC0, 'ё'},
		{51, 1, false, 0xBC, 'б'},
		{52, 1, false, 0xBE, 'ю'},
		{4, 1, true, '3', '№'},
	}
	for _, tc := range checks {
		vk, ch := translateEvdevKey(tc.evdev, Modifiers{Shift: tc.shift}, false, tc.group, km)
		if vk != tc.wantVK || ch != tc.wantCh {
			t.Fatalf("evdev=%d group=%d shift=%v: получено vk=0x%X ch=%q, ожидалось vk=0x%X ch=%q",
				tc.evdev, tc.group, tc.shift, vk, ch, tc.wantVK, tc.wantCh)
		}
	}
}

func TestWaylandEvdevVKExtendedAndKeyDownChar(t *testing.T) {
	if !evdevIsExtended(97) || !evdevIsExtended(100) || !evdevIsExtended(105) || !evdevIsExtended(96) {
		t.Fatal("ожидался Extended=true для RCtrl, RAlt, Left, KP_Enter")
	}
	if evdevIsExtended(29) || evdevIsExtended(42) || evdevIsExtended(28) {
		t.Fatal("ожидался Extended=false для LCtrl, LShift, Enter")
	}
	if evdevToVK(58) != 0x14 || evdevToVK(29) != 0x11 || evdevToVK(42) != 0x10 || evdevToVK(125) != 0x5B {
		t.Fatal("некорректные VK для модификаторов и CapsLock")
	}

	km := parseXKBKeymap(`
xkb_keymap {
xkb_keycodes "evdev" { <AD11> = 34; };
xkb_symbols "pc+us+ru:2" {
    key <AD11> {
        symbols[Group1]= [ bracketleft, braceleft ],
        symbols[Group2]= [ Cyrillic_ha, Cyrillic_HA ]
    };
};
};
`)

	disp := &wlDisplay{windows: make(map[uint32]*waylandWindow)}
	var got []Event
	w := &waylandWindow{
		disp:      disp,
		surfaceID: 55,
		handler:   func(ev Event) { got = append(got, ev) },
	}
	disp.windows[w.surfaceID] = w

	seat := &wlSeatState{
		disp:              disp,
		keyboardSurfaceID: w.surfaceID,
		keymap:            km,
		xkbGroup:          1, // русская раскладка
	}

	// Нажатие 'х' (evdev 26)
	var down wlWriter
	down.uint32(1)
	down.uint32(10)
	down.uint32(26)
	down.uint32(1)
	seat.handleKeyboardEvent(wlEvent{Opcode: wlKeyboardEventKey, Payload: down.bytes()})

	if len(got) != 1 || got[0].Type != EventKeyDown || got[0].KeyCode != 0xDB || got[0].Char != 'х' || got[0].ScanCode != 34 {
		t.Fatalf("ожидалось одно событие EventKeyDown с VK=0xDB, Char='х', ScanCode=34; получено: %+v", got)
	}

	// При зажатом Ctrl Char должен быть 0
	got = nil
	seat.mods.Ctrl = true
	seat.handleKeyboardEvent(wlEvent{Opcode: wlKeyboardEventKey, Payload: down.bytes()})
	if len(got) != 1 || got[0].Type != EventKeyDown || got[0].Char != 0 {
		t.Fatalf("при Ctrl ожидался только EventKeyDown с Char=0; получено: %+v", got)
	}
}

func TestWaylandPerWindowWakeUp(t *testing.T) {
	conn, _ := newTestWaylandPair(t)
	disp := &wlDisplay{
		conn:    conn,
		windows: make(map[uint32]*waylandWindow),
	}
	var w1Wakes, w2Wakes int
	w1 := &waylandWindow{
		disp:      disp,
		surfaceID: 101,
		handler: func(ev Event) {
			if ev.Type == EventWakeUp {
				w1Wakes++
			}
		},
	}
	w2 := &waylandWindow{
		disp:      disp,
		surfaceID: 102,
		handler: func(ev Event) {
			if ev.Type == EventWakeUp {
				w2Wakes++
			}
		},
	}
	disp.windows[w1.surfaceID] = w1
	disp.windows[w2.surfaceID] = w2

	w2.WakeUp()
	disp.flushWakeUps()

	if w1Wakes != 0 || w2Wakes != 1 {
		t.Fatalf("ожидалось w1Wakes=0, w2Wakes=1; получено w1=%d, w2=%d", w1Wakes, w2Wakes)
	}
}

func TestWaylandPresentRectOptimizationAndCSDCache(t *testing.T) {
	conn, serverFD := newTestWaylandPair(t)
	disp := &wlDisplay{
		conn:          conn,
		shmID:         5,
		compositorVer: 4,
		windows:       make(map[uint32]*waylandWindow),
	}
	w := &waylandWindow{
		disp:       disp,
		surfaceID:  30,
		width:      4,
		height:     4,
		scale:      1.0,
		csdEnabled: true,
		csdTitle:   "Title 1",
	}
	w.configured.Store(true)

	// 1. Проверяем кэш CSD-шапки: повторный вызов с теми же параметрами не меняет поколение.
	barH := w.csdHeightPx()
	_, gen1 := w.ensureCSDCache(64, barH)
	_, gen2 := w.ensureCSDCache(64, barH)
	if gen1 == 0 || gen1 != gen2 {
		t.Fatalf("кэш CSD перерисовался без изменений: gen1=%d gen2=%d", gen1, gen2)
	}
	w.mu.Lock()
	w.csdTitle = "Title 2"
	w.mu.Unlock()
	_, gen3 := w.ensureCSDCache(64, barH)
	if gen3 <= gen2 {
		t.Fatalf("кэш CSD не обновился при смене заголовка: gen2=%d gen3=%d", gen2, gen3)
	}

	// 2. Проверяем PresentRect без CSD: формат XRGB8888, partial copy для двойного буфера и единичный frame callback.
	w.mu.Lock()
	w.csdEnabled = false
	w.mu.Unlock()

	pix := make([]byte, 4*4*4)
	for i := range pix {
		pix[i] = 0x11
	}
	// Кадр 1 -> buffers[0] (fullSync)
	w.PresentRect(pix, 4, 4, 0, 0, 4, 4)

	msgs1 := readAllServerWLMsgs(t, serverFD)
	var sawXRGB bool
	var frameCount1 int
	for _, m := range msgs1 {
		if m.opcode == wlShmPoolCreateBuffer && len(m.payload) == 24 {
			format := binary.LittleEndian.Uint32(m.payload[20:24])
			if format == wlShmFormatXRGB88 {
				sawXRGB = true
			}
		}
		if m.objID == w.surfaceID && m.opcode == wlSurfaceFrame {
			frameCount1++
		}
	}
	if !sawXRGB {
		t.Fatal("ожидался формат wlShmFormatXRGB88 при создании shm-буфера")
	}
	if frameCount1 != 1 {
		t.Fatalf("ожидался 1 wl_surface.frame callback, получено %d", frameCount1)
	}

	// Кадр 2 (пока framePending == true): меняем только пиксель (1, 1) -> buffers[1] (fullSync).
	pix[(1*4+1)*4] = 0xAA
	w.PresentRect(pix, 4, 4, 1, 1, 1, 1)

	msgs2 := readAllServerWLMsgs(t, serverFD)
	for _, m := range msgs2 {
		if m.objID == w.surfaceID && m.opcode == wlSurfaceFrame {
			t.Fatal("не должен создаваться повторный wl_surface.frame callback, пока framePending == true")
		}
	}

	// Освобождаем buffers[0], меняем пиксель (2, 2) и делаем кадр 3 -> buffers[0].
	// Благодаря pendingDirty в buffers[0] должны попасть и (1, 1)=0xAA из кадра 2, и (2, 2)=0xBB из кадра 3.
	w.buffers[0].busy.Store(false)
	pix[(2*4+2)*4] = 0xBB
	w.PresentRect(pix, 4, 4, 2, 2, 1, 1)

	if w.buffers[0].data[(1*4+1)*4] != 0xAA || w.buffers[0].data[(2*4+2)*4] != 0xBB {
		t.Fatalf("partial copy не синхронизировал prevDirty: (1,1)=0x%X (2,2)=0x%X",
			w.buffers[0].data[(1*4+1)*4], w.buffers[0].data[(2*4+2)*4])
	}
}

func TestParseXKBKeymapHexKeysyms(t *testing.T) {
	// Формат GNOME Mutter / libxkbcommon, где keysym заданы hex-числами 0x...
	sample := `
xkb_keymap {
xkb_keycodes "(unnamed)" {
    <AD01> = 24;
    <AD02> = 25;
    <AE03> = 12;
};
xkb_symbols "(unnamed)" {
    key <AD01> {
        symbols[1]= [ 0x71, 0x51 ],
        symbols[2]= [ 0x6ca, 0x6ea ]
    };
    key <AD02> {
        symbols[1]= [ 0x77, 0x57 ],
        symbols[2]= [ 0x6c3, 0x6e3 ]
    };
    key <AE03> {
        symbols[1]= [ 0x33, 0x23 ],
        symbols[2]= [ 0x33, 0x6b0 ]
    };
};
};
`
	km := parseXKBKeymap(sample)
	if km == nil {
		t.Fatal("parseXKBKeymap вернул nil для hex keysym")
	}
	if _, ch := translateEvdevKey(16, Modifiers{}, false, 0, km); ch != 'q' {
		t.Fatalf("group 0 lower: ch=%q, want 'q'", ch)
	}
	if _, ch := translateEvdevKey(16, Modifiers{}, false, 1, km); ch != 'й' {
		t.Fatalf("group 1 lower: ch=%q, want 'й'", ch)
	}
	if _, ch := translateEvdevKey(16, Modifiers{Shift: true}, false, 1, km); ch != 'Й' {
		t.Fatalf("group 1 shift: ch=%q, want 'Й'", ch)
	}
	if _, ch := translateEvdevKey(17, Modifiers{}, false, 1, km); ch != 'ц' {
		t.Fatalf("evdev 17 group 1: ch=%q, want 'ц'", ch)
	}
	if _, ch := translateEvdevKey(4, Modifiers{Shift: true}, false, 1, km); ch != '№' {
		t.Fatalf("evdev 4 group 1 shift: ch=%q, want '№'", ch)
	}
}

func TestLinuxKeypadNumLockX11AndWayland(t *testing.T) {
	// 1. X11: lookup с ModMask2 (NumLock) и маппинг KP_* -> VK / Rune
	kmX11 := &x11KeyMap{
		minKeycode:  79,
		maxKeycode:  91,
		symsPerCode: 2,
		groupStride: 2,
		keysyms: []xproto.Keysym{
			0xFF95, 0xFFB7, // 79: KP_Home / KP_7
			0xFF97, 0xFFB8, // 80: KP_Up / KP_8
			0xFF9A, 0xFFB9, // 81: KP_Page_Up / KP_9
			0xFFAD, 0xFFAD, // 82: KP_Subtract
			0xFF96, 0xFFB4, // 83: KP_Left / KP_4
			0xFF9D, 0xFFB5, // 84: KP_Begin / KP_5
			0xFF98, 0xFFB6, // 85: KP_Right / KP_6
			0xFFAB, 0xFFAB, // 86: KP_Add
			0xFF9C, 0xFFB1, // 87: KP_End / KP_1
			0xFF99, 0xFFB2, // 88: KP_Down / KP_2
			0xFF9B, 0xFFB3, // 89: KP_Page_Down / KP_3
			0xFF9E, 0xFFB0, // 90: KP_Insert / KP_0
			0xFF9F, 0xFFAE, // 91: KP_Delete / KP_Decimal
		},
	}

	// NumLock включён (ModMask2): KP_7 -> VK_NUMPAD7, '7'
	sym, _ := kmX11.lookup(79, xproto.ModMask2)
	if sym != 0xFFB7 || x11KeysymToVK(sym) != 0x67 || x11KeysymToRune(sym) != '7' {
		t.Fatalf("X11 NumLock ON KP_7: sym=0x%X vk=0x%X rune=%q", sym, x11KeysymToVK(sym), x11KeysymToRune(sym))
	}
	// NumLock выключен: KP_7 -> KP_Home (0x24), rune=0
	sym, _ = kmX11.lookup(79, 0)
	if sym != 0xFF95 || x11KeysymToVK(sym) != 0x24 || x11KeysymToRune(sym) != 0 {
		t.Fatalf("X11 NumLock OFF KP_7: sym=0x%X vk=0x%X rune=%q", sym, x11KeysymToVK(sym), x11KeysymToRune(sym))
	}
	// Знаки KP_Multiply..KP_Divide
	if x11KeysymToVK(0xFFAA) != 0x6A || x11KeysymToRune(0xFFAA) != '*' ||
		x11KeysymToVK(0xFFAB) != 0x6B || x11KeysymToRune(0xFFAB) != '+' ||
		x11KeysymToVK(0xFFAD) != 0x6D || x11KeysymToRune(0xFFAD) != '-' ||
		x11KeysymToVK(0xFFAE) != 0x6E || x11KeysymToRune(0xFFAE) != '.' ||
		x11KeysymToVK(0xFFAF) != 0x6F || x11KeysymToRune(0xFFAF) != '/' {
		t.Fatal("некорректный маппинг арифметических KP_* в X11")
	}

	// 2. Wayland: translateEvdevKeyWithNumLock
	if vk, ch := translateEvdevKeyWithNumLock(71, Modifiers{}, false, true, 0, nil); vk != 0x67 || ch != '7' {
		t.Fatalf("Wayland NumLock ON KP_7: vk=0x%X ch=%q", vk, ch)
	}
	if vk, ch := translateEvdevKeyWithNumLock(71, Modifiers{}, false, false, 0, nil); vk != 0x24 || ch != 0 {
		t.Fatalf("Wayland NumLock OFF KP_7: vk=0x%X ch=%q", vk, ch)
	}
	if vk, ch := translateEvdevKeyWithNumLock(55, Modifiers{}, false, false, 0, nil); vk != 0x6A || ch != '*' {
		t.Fatalf("Wayland KP_Multiply: vk=0x%X ch=%q", vk, ch)
	}
	if vk, ch := translateEvdevKeyWithNumLock(98, Modifiers{}, false, false, 0, nil); vk != 0x6F || ch != '/' {
		t.Fatalf("Wayland KP_Divide: vk=0x%X ch=%q", vk, ch)
	}
}




