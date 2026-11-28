# UI Framework Benchmarks (Windows)

**Test Machine:** Майкрософт Windows 11 Pro (64-bit), AMD Ryzen 5 5600G with Radeon Graphics (12 logical CPUs), 31.4 GB RAM, `go version go1.26.2 windows/amd64`

Minimal window (480x320) with a label, text input, and click counter button.
Measured after 5s warmup over a 5s idle window (including child processes such as WebView2).

| Framework | CGO | Binary Size | Startup Time | Processes | Working Set (RAM) | Private Memory | Idle CPU |
| --- | :---: | ---: | ---: | ---: | ---: | ---: | ---: |
| AnyUI | 0 | 3.08 MB | 21.78 ms | 1 | 39.35 MB | 26.27 MB | 0% |
| Gio | 0 | 6.52 MB | 646.41 ms | 1 | 56.7 MB | 39.77 MB | 0% |
| Fyne | 1 | 23.29 MB | 494.07 ms | 1 | 172.52 MB | 161.26 MB | 0% |
| Wails | 0 | 10.66 MB | 647.12 ms | 7 | 412.91 MB | 178.84 MB | 0% |

- **WebView2 Runtime (required by Wails):** 1 151,2 MB (v158.0.4370.45) on disk.
- **Startup Time measurement:** time from main() start to first rendered frame (AnyUI, Gio), foreground lifecycle (Fyne), or OnDomReady (Wails).
