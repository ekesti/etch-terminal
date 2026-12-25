## ekesti.dev/etch-terminal

A headless-first, pure-Go, GPU-accelerated terminal emulator and PTY widget library for [Etch](https://ekesti.dev/etch), powered by `charm.land/cvt` for VT emulation and `github.com/charmbracelet/x/xpty` for cross-platform Unix PTY and Windows ConPTY sessions.

### Packages

- `vt` — Backend-agnostic virtual terminal abstraction (`vt.Engine`) with thread-safe zero-allocation screen snapshots, per-row dirty generation tracking, configurable scrollback with reflow, SGR 16/256/truecolor and underline styles, selection (character, word, line, and rectangular block), plain and regex search, OSC handlers (window title, OSC 7 CWD, OSC 8 hyperlinks, OSC 52 clipboard policy, OSC 133 semantic prompt marks, OSC 9/777 notifications, OSC 9;4 progress), URL and file-path auto-detection, and xterm/Kitty/SGR input encoding.
- `pty` — Pure-Go cross-platform pseudo-terminal layer (Unix PTY and Windows ConPTY), shell and environment detection, an in-memory `MockPTY` for deterministic testing, and a coalesced `Session` bridging PTY I/O with a `vt.Engine`.
- `view` — GPU-accelerated Etch `Terminal` and `SessionTerminal` components with exact monospace cell metrics, dynamic viewport-to-PTY resizing, per-row run caching, crisp geometric box-drawing and block-element rendering, smooth cursor blink and visual bell flash, keyboard/IME/mouse/scrollback handling, hyperlinks, search highlighting, `ThemeFromLimn`, accessibility, and customizable `*Parts` overlay hooks.

### Install

```bash
go get ekesti.dev/etch-terminal
```

### Verification

```bash
CGO_ENABLED=0 go build ./...
CGO_ENABLED=0 go vet ./...
CGO_ENABLED=0 go test -count=1 ./...
CGO_ENABLED=1 go test -race -count=1 ./...
```

### Examples

- `go run ./examples/terminal-app`
- `go run ./examples/multi-pane`
