// Package etchterminal is the root module documentation package for
// ekesti.dev/etch-terminal, a strictly layered, pure-Go terminal emulator,
// cross-platform PTY session runner, and Etch UI widget.
//
// Packages:
//   - vt: backend-agnostic virtual terminal abstraction, thread-safe screen
//     snapshots, dirty-row tracking, scrollback, selection, search, OSC
//     handlers, URL detection, and xterm/Kitty/SGR input encoding (powered by
//     charm.land/cvt; zero Etch dependencies).
//   - pty: pure-Go cross-platform PTY (Unix PTY + Windows ConPTY), batched
//     Session bridging PTY I/O to vt.Terminal, shell detection, and MockPTY
//     for deterministic testing (zero Etch dependencies).
//   - view: headless-first Etch terminal widget with GPU-rendered cell grid,
//     L1 cursor blink, keyboard/IME/mouse interaction, search, and theming.
package etchterminal
