**English** | [Русский](README.ru.md)

# AnyUI (`anyui`)

[![License](https://img.shields.io/badge/License-Apache_2.0-blue.svg)](LICENSE)
[![Go Version](https://img.shields.io/badge/Go-1.26+-00ADD8.svg)](go.mod)
[![CGO](https://img.shields.io/badge/CGO-Disabled_(Win%2FLinux)-success.svg)](#platform-support)

A lightweight, embeddable cross-platform Go UI framework powered by a pure-Go software 2D renderer — **no WebView2, no OpenGL/GPU, and no CGO** on Windows and Linux.

Designed for desktop tools, system utilities, background services with a tray icon, and environments without hardware acceleration (servers, VMs, RDP, SSH X11 forwarding).

---

## Screenshots

| | |
| :---: | :---: |
| ![Screenshot 1](docs/images/1.png) | ![Screenshot 2](docs/images/2.png) |
| ![Screenshot 3](docs/images/3.png) | ![Screenshot 4](docs/images/4.png) |

---

## Key Features

- **Zero Idle CPU Usage:** the OS event loop sleeps until woken by user input, `App.Dispatch`, or active animations.
- **Software 2D Renderer (`render`):** anti-aliased SDF primitives, linear/radial gradients, soft shadows (`BoxShadow`), backdrop blur, SVG icon rasterization with tinting, LRU glyph/image caches, and dirty-rectangle presentation.
- **Pure Go on Windows & Linux (`CGO_ENABLED=0`):** builds compact standalone binaries (3–5 MB) with zero external runtime dependencies.
- **Rich Widget Set (`ui`):** Immediate Mode API with `Button`, `TextInput`, `MaskedInput`, `TextArea`, `Select`, `MultiSelect`, `Table`, `TreeView`, `ListView`, `TabBar`, `MenuBar`, `Toolbar`, `StatusBar`, `LogView`, charts (`Sparkline`, `LineChart`, `BarChart`), `DatePicker`, `TimePicker`, `ColorPicker`, `Modal`, `Drawer`, `SplitPane`, and more.
- **Flexible Layout & Styling:** `Row`, `Column`, `RowFlex`, `ColumnFlex`, `Grid`, `FormLayout`, `Flow`, `ScrollView`, `Card`, `Page`, built-in themes (`NavyTheme`, `DarkTheme`, `LightTheme`, `SystemTheme`), and functional `Option` modifiers.
- **System Integration (`platform`):** system tray, native notifications, file/folder/message dialogs, text & image clipboard, file Drag & Drop, `Frameless` / custom `TitleBar`, `SingleInstance`, `WindowState` persistence, multi-window support, and `i18n`.

---

## Platform Support

| Platform | Backend | CGO | Status |
| --- | --- | --- | --- |
| **Windows** (10 / 11 / Server) | Win32 + GDI + DWM | `CGO_ENABLED=0` | Supported |
| **Linux (X11)** | `xgb` + MIT-SHM / PutImage | `CGO_ENABLED=0` | Supported |
| **Linux (Wayland)** | Native Wayland (`wl_shm`, `xdg_shell`) | `CGO_ENABLED=0` | Supported |
| **macOS** | Cocoa / AppKit | `CGO_ENABLED=1` | Supported |
| **Android** | NDK + `NativeActivity` | `CGO_ENABLED=1` | Planned |

---

## Benchmarks

Minimal `480x320` window (label, text input, click counter button) measured on **Windows 11 Pro (64-bit), AMD Ryzen 5 5600G (12 logical CPUs), 31.4 GB RAM, `go1.26.2 windows/amd64`** after 5s warmup over a 5s idle window (including child processes such as WebView2):

| Framework | CGO | Binary Size | Startup Time | Processes | Working Set (RAM) | Private Memory | Idle CPU |
| --- | :---: | ---: | ---: | ---: | ---: | ---: | ---: |
| **AnyUI** | `0` | **3.08 MB** | **21.78 ms** | **1** | **39.35 MB** | **26.27 MB** | **0%** |
| **Gio** | `0` | 6.52 MB | 646.41 ms | 1 | 56.70 MB | 39.77 MB | 0% |
| **Fyne** | `1` | 23.29 MB | 494.07 ms | 1 | 172.52 MB | 161.26 MB | 0% |
| **Wails** | `0` | 10.66 MB | 647.12 ms | 7 | 412.91 MB | 178.84 MB | 0% |

- **WebView2 Runtime (required by Wails):** `1151.2 MB` (`v158.0.4370.45`) on disk.
- Reproduce on your own machine: see [benchmarks/](benchmarks/README.md) (`.\run.ps1`).

---

## Quick Start

```bash
go get github.com/kirpicheff/anyui
```

```go
package main

import (
	"log"

	"github.com/kirpicheff/anyui"
)

func main() {
	app := anyui.NewApp(anyui.Config{
		Title:  "My App",
		Width:  960,
		Height: 600,
		Theme:  anyui.NavyTheme(),
	})

	name := ""
	enabled := true

	err := app.Run(func(ui *anyui.UI) {
		ui.Padding(20, func() {
			ui.Column(12, func() {
				ui.Label("Settings", anyui.FontSize(18), anyui.Bold())
				ui.TextInput("inp_name", &name, "Enter name", anyui.Width(260))
				ui.Toggle("tgl_on", "Enable notifications", &enabled)
				if ui.Button("btn_save", "Save", anyui.Primary()) {
					log.Println("Saved:", name, enabled)
				}
			})
		})
	})
	if err != nil {
		log.Fatal(err)
	}
}
```

To run the interactive widget showcase:

```bash
go run ./cmd/demo
```

---

## Documentation

- [Overview & Architecture](docs/en/README.md)
- [Widgets & Layout](docs/en/widgets.md)
- [Graphics & 2D Rendering](docs/en/graphics.md)
- [Themes & Styling](docs/en/theming.md)
- [System Integration (Windows, Tray, Dialogs, Linux)](docs/en/system.md)
- [Testing & Headless Runtime](docs/en/testing.md)
- [Units & Typing (Dp / Px)](docs/en/units.md)
- LLM API Reference: [llms.txt](llms.txt) (compact) and [llms-full.txt](llms-full.txt) (full)

You can also inspect the Go API directly from the terminal:

```bash
go doc .
go doc -all .
```

---

## Support the Project

AnyUI is developed in my free time. If it saved you hours of work and RAM, you can buy me a coffee:

- [Support via Tribute (International: Cards, Apple/Google Pay)](https://web.tribute.tg/d/Ung)
- [Support via Boosty (RU)](https://boosty.to/artemalabin/donate)

---

## License

Licensed under the [Apache License 2.0](LICENSE). See [NOTICE](NOTICE) for attribution details.
