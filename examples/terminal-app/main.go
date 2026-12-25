package main

import (
	"fmt"
	"log"

	"ekesti.dev/etch"
	"ekesti.dev/etch-terminal/pty"
	"ekesti.dev/etch-terminal/view"
	"ekesti.dev/etch-terminal/vt"
	"ekesti.dev/etch/ui"
)

func main() {
	etch.App.SetName("Etch Terminal")

	var termCtrl view.TerminalController
	titleState := ui.NewState("Etch Terminal")
	cwdState := ui.NewState("")
	statusState := ui.NewState(vt.ShellUnknown)
	fontSizeState := ui.NewState(float32(13))
	gridState := ui.NewState("80×24")

	sess, err := pty.StartSession(
		pty.Config{Cols: 80, Rows: 24},
		pty.SessionOptions{
			OnOutput: termCtrl.Refresh,
			OnExit: func(pty.ExitStatus) {
				termCtrl.Refresh()
			},
		},
	)
	if err != nil {
		log.Fatalf("start shell session: %v", err)
	}
	defer sess.Close()

	rootView := ui.New(func(c *ui.Ctx) {
		ui.Col(c).Fill().Bg(ui.Hex(0x1A1B26)).Body(func() {
			// Compact header bar with live OSC title, CWD, shell status, zoom, and find.
			ui.Scope(c, func(c *ui.Ctx) {
				title := titleState.Get(c)
				cwd := cwdState.Get(c)
				shellStatus := statusState.Get(c)
				fontSize := fontSizeState.Get(c)
				grid := gridState.Get(c)

				ui.Row(c).
					Size(ui.Pct(100), ui.Px(34)).
					PadXY(12, 0).
					Gap(10).
					Cross(ui.AlignCenter).
					Bg(ui.Hex(0x24283B)).
					Border(ui.Border{Width: 1, Color: ui.RGBA(1, 1, 1, 0.08)}).
					Body(func() {
						dotColor := ui.Hex(0x565F89)
						switch shellStatus {
						case vt.ShellRunning:
							dotColor = ui.Hex(0xE0AF68)
						case vt.ShellIdle:
							dotColor = ui.Hex(0x9ECE6A)
						}
						ui.Box(c).Size(ui.Px(8), ui.Px(8)).Radius(4).Bg(dotColor)
						ui.Text(c, title).Fg(ui.Hex(0xC0CAF5))
						if cwd != "" {
							ui.Text(c, cwd).Fg(ui.Hex(0x7AA2F7))
						}
						ui.Spacer(c)
						ui.Text(c, grid).Fg(ui.Hex(0x565F89))
						ui.Box(c).PadXY(6, 2).Radius(4).Bg(ui.RGBA(1, 1, 1, 0.08)).
							OnClick(func(*ui.InputEvent) {
								fontSizeState.Set(max(fontSize-1, 9))
							}).Body(func() { ui.Text(c, "-").Fg(ui.Hex(0xC0CAF5)) })
						ui.Text(c, fmt.Sprintf("%.0fpx", fontSize)).Fg(ui.Hex(0xA9B1D6))
						ui.Box(c).PadXY(6, 2).Radius(4).Bg(ui.RGBA(1, 1, 1, 0.08)).
							OnClick(func(*ui.InputEvent) {
								fontSizeState.Set(min(fontSize+1, 28))
							}).Body(func() { ui.Text(c, "+").Fg(ui.Hex(0xC0CAF5)) })
						ui.Box(c).PadXY(8, 2).Radius(4).Bg(ui.RGBA(1, 1, 1, 0.08)).
							OnClick(func(*ui.InputEvent) {
								termCtrl.OpenSearch("")
							}).Body(func() { ui.Text(c, "Find").Fg(ui.Hex(0xC0CAF5)) })
					})
			})

			// GPU-accelerated terminal surface.
			ui.Scope(c, func(c *ui.Ctx) {
				th := view.TokyoNightTheme()
				th.Font.Size = fontSizeState.Get(c)
				th.MinimumContrast = 4.5

				view.SessionTerminal(c, sess, view.TerminalOpts{
					Theme:           th,
					Controller:      &termCtrl,
					OptionAsAlt:     view.OptionAsAltBoth,
					DefaultOverlays: true,
					OnTitle: func(t string) {
						if t != "" {
							titleState.Set(t)
						}
					},
					OnCWD: func(dir string) {
						cwdState.Set(dir)
					},
					OnShellStatus: func(st vt.ShellStatus, _ int) {
						statusState.Set(st)
					},
					OnResize: func(cols, rows int) {
						gridState.Set(fmt.Sprintf("%d×%d", cols, rows))
					},
					OnZoom: func(delta float32) {
						if delta == 0 {
							fontSizeState.Set(13)
						} else {
							cur := fontSizeState.Peek()
							fontSizeState.Set(min(max(cur+delta, 9), 28))
						}
					},
					OnHyperlink: func(link vt.LinkSpan) {
						log.Printf("hyperlink clicked: %s", link.URL)
					},
				}).Fill()
			})
		})
	})

	etch.App.WhenReady(func() {
		if _, err := etch.NewWindow(etch.WindowOptions{
			Title:           "Etch Terminal",
			Width:           960,
			Height:          640,
			BackgroundColor: "#1a1b26",
			Content:         rootView.Content(),
		}); err != nil {
			log.Fatal(err)
		}
		termCtrl.Focus()
	})
	log.Fatal(etch.App.Run())
}
