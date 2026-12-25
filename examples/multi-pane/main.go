package main

import (
	"fmt"
	"log"
	"sync/atomic"

	"ekesti.dev/etch"
	"ekesti.dev/etch-terminal/pty"
	"ekesti.dev/etch-terminal/view"
	"ekesti.dev/etch-terminal/vt"
	"ekesti.dev/etch/ui"
	limntheme "ekesti.dev/limn/theme"
)

type themePreset struct {
	name  string
	theme view.Theme
}

func loadThemePresets() []themePreset {
	presets := []themePreset{
		{name: "Tokyo Night", theme: view.TokyoNightTheme()},
		{name: "Catppuccin", theme: view.CatppuccinMochaTheme()},
		{name: "Dracula", theme: view.DraculaTheme()},
		{name: "Solarized Dark", theme: view.SolarizedDarkTheme()},
		{name: "Default Light", theme: view.DefaultLightTheme()},
	}
	if lt, ok := limntheme.ByName("one-dark"); ok {
		presets = append(presets, themePreset{name: "Limn One Dark", theme: view.ThemeFromLimn(lt)})
	}
	return presets
}

type pane struct {
	id     int
	title  string
	dir    string
	status vt.ShellStatus
	sess   *pty.Session
	ctrl   view.TerminalController
}

func (p *pane) close() {
	if p != nil && p.sess != nil {
		_ = p.sess.Close()
	}
}

type splitDir uint8

const (
	splitSingle splitDir = iota
	splitHorizontal
	splitVertical
)

type tabState struct {
	id     int
	name   string
	layout splitDir
	panes  []*pane
	active int
	zoomed bool
}

var nextID atomic.Int64

func spawnPane(dir string, onChange func()) (*pane, error) {
	id := int(nextID.Add(1))
	p := &pane{
		id:    id,
		title: fmt.Sprintf("shell %d", id),
		dir:   dir,
	}
	sess, err := pty.StartSession(
		pty.Config{Cols: 80, Rows: 24, Dir: dir},
		pty.SessionOptions{
			OnOutput: p.ctrl.Refresh,
			OnExit: func(pty.ExitStatus) {
				p.ctrl.Refresh()
				onChange()
			},
		},
	)
	if err != nil {
		return nil, err
	}
	p.sess = sess
	return p, nil
}

func main() {
	etch.App.SetName("Etch Multi-Pane Terminal")

	presets := loadThemePresets()
	themeIdx := ui.NewState(0)
	rev := ui.NewState(uint64(0))
	bump := func() {
		rev.Update(func(n uint64) uint64 { return n + 1 })
	}

	firstPane, err := spawnPane("", bump)
	if err != nil {
		log.Fatalf("spawn initial shell: %v", err)
	}
	tabs := []*tabState{
		{
			id:     1,
			name:   "Workspace 1",
			layout: splitSingle,
			panes:  []*pane{firstPane},
		},
	}
	activeTab := 0

	defer func() {
		for _, tb := range tabs {
			for _, p := range tb.panes {
				p.close()
			}
		}
	}()

	currentPane := func() *pane {
		tb := tabs[activeTab]
		if tb.active < 0 || tb.active >= len(tb.panes) {
			return tb.panes[0]
		}
		return tb.panes[tb.active]
	}

	addTab := func() {
		dir := currentPane().ctrl.Dir()
		p, err := spawnPane(dir, bump)
		if err != nil {
			log.Printf("new tab failed: %v", err)
			return
		}
		id := len(tabs) + 1
		tabs = append(tabs, &tabState{
			id:     id,
			name:   fmt.Sprintf("Workspace %d", id),
			layout: splitSingle,
			panes:  []*pane{p},
		})
		activeTab = len(tabs) - 1
		bump()
		p.ctrl.Focus()
	}

	splitActive := func(dir splitDir) {
		tb := tabs[activeTab]
		if len(tb.panes) >= 2 {
			tb.layout = dir
			tb.zoomed = false
			bump()
			return
		}
		p, err := spawnPane(currentPane().ctrl.Dir(), bump)
		if err != nil {
			log.Printf("split pane failed: %v", err)
			return
		}
		tb.panes = append(tb.panes, p)
		tb.layout = dir
		tb.active = len(tb.panes) - 1
		tb.zoomed = false
		bump()
		p.ctrl.Focus()
	}

	restartPane := func(p *pane) {
		dir := p.ctrl.Dir()
		if dir == "" {
			dir = p.dir
		}
		p.close()
		sess, err := pty.StartSession(
			pty.Config{Cols: 80, Rows: 24, Dir: dir},
			pty.SessionOptions{
				OnOutput: p.ctrl.Refresh,
				OnExit: func(pty.ExitStatus) {
					p.ctrl.Refresh()
					bump()
				},
			},
		)
		if err != nil {
			log.Printf("restart pane failed: %v", err)
			return
		}
		p.sess = sess
		bump()
		p.ctrl.Focus()
	}

	rootView := ui.New(func(c *ui.Ctx) {
		_ = rev.Get(c)
		preset := presets[themeIdx.Get(c)%len(presets)]
		th := preset.theme
		tb := tabs[activeTab]

		ui.Col(c).Fill().Bg(th.Background).Body(func() {
			// Tab & toolbar strip.
			ui.Row(c).
				Size(ui.Pct(100), ui.Px(38)).
				PadXY(10, 0).
				Gap(6).
				Cross(ui.AlignCenter).
				Bg(th.OverlayBg).
				Border(ui.Border{Width: 1, Color: th.OverlayBorder}).
				Body(func() {
					for i, item := range tabs {
						idx := i
						bg := th.BadgeBg
						fg := th.OverlayMuted
						if idx == activeTab {
							bg = th.Link.WithAlpha(0.22)
							fg = th.OverlayFg
						}
						ui.Row(c).
							PadXY(10, 4).
							Radius(5).
							Gap(6).
							Cross(ui.AlignCenter).
							Bg(bg).
							OnClick(func(*ui.InputEvent) {
								activeTab = idx
								bump()
								currentPane().ctrl.Focus()
							}).
							Body(func() {
								ui.Text(c, item.name).Fg(fg)
							})
					}

					actionBtn := func(label string, fn func()) {
						ui.Box(c).PadXY(8, 4).Radius(5).Bg(th.BadgeBg).
							OnClick(func(*ui.InputEvent) { fn() }).
							Body(func() { ui.Text(c, label).Fg(th.OverlayFg) })
					}

					actionBtn("+ Tab", addTab)
					ui.Spacer(c)
					actionBtn("Split H", func() { splitActive(splitHorizontal) })
					actionBtn("Split V", func() { splitActive(splitVertical) })
					if len(tb.panes) > 1 {
						zoomLabel := "Zoom"
						if tb.zoomed {
							zoomLabel = "Unzoom"
						}
						actionBtn(zoomLabel, func() {
							tb.zoomed = !tb.zoomed
							bump()
						})
					}
					actionBtn("Find", func() {
						currentPane().ctrl.OpenSearch("")
					})
					actionBtn("Theme: "+preset.name, func() {
						themeIdx.Set((themeIdx.Peek() + 1) % len(presets))
					})
				})

			// Pane workspace container.
			renderPane := func(p *pane, idx int) {
				isActive := idx == tb.active
				borderCol := th.OverlayBorder
				if isActive && len(tb.panes) > 1 && !tb.zoomed {
					borderCol = th.Link.WithAlpha(0.65)
				}
				ui.Box(c).
					Fill().
					Border(ui.Border{Width: 1, Color: borderCol}).
					OnClick(func(*ui.InputEvent) {
						if tb.active != idx {
							tb.active = idx
							bump()
						}
					}).
					Body(func() {
						view.SessionTerminal(c, p.sess, view.TerminalOpts{
							Theme:           th,
							Controller:      &p.ctrl,
							DimUnfocused:    0.84,
							OptionAsAlt:     view.OptionAsAltBoth,
							DefaultOverlays: true,
							OnTitle: func(title string) {
								if title != "" && title != p.title {
									p.title = title
								}
							},
							OnCWD: func(dir string) {
								p.dir = dir
							},
							OnShellStatus: func(st vt.ShellStatus, _ int) {
								p.status = st
							},
							RenderExitBanner: func(c *ui.Ctx, parts *view.ExitBannerParts) {
								ui.Row(c).
									Absolute().
									Inset(ui.Edge{Left: 10, Right: 10, Bottom: 10}).
									Bg(parts.Theme.OverlayBg).
									Border(ui.Border{Width: 1, Color: parts.Theme.Warning}).
									Radius(6).
									PadXY(10, 6).
									Gap(8).
									Cross(ui.AlignCenter).
									Body(func() {
										ui.Text(c, fmt.Sprintf("Exited (%d)", parts.Status.Code)).Fg(parts.Theme.Warning)
										ui.Box(c).PadXY(8, 2).Radius(4).Bg(parts.Theme.Link.WithAlpha(0.25)).
											OnClick(func(ev *ui.InputEvent) {
												restartPane(p)
												ev.StopPropagation()
											}).Body(func() { ui.Text(c, "Restart").Fg(parts.Theme.Link) })
										ui.Box(c).PadXY(8, 2).Radius(4).Bg(parts.Theme.BadgeBg).
											OnClick(func(ev *ui.InputEvent) {
												parts.Dismiss()
												ev.StopPropagation()
											}).Body(func() { ui.Text(c, "Dismiss").Fg(parts.Theme.OverlayMuted) })
									})
							},
						}).Fill()
					})
			}

			if tb.zoomed || len(tb.panes) == 1 {
				renderPane(currentPane(), tb.active)
			} else if tb.layout == splitVertical {
				ui.Col(c).Fill().Gap(4).Body(func() {
					for i, p := range tb.panes {
						renderPane(p, i)
					}
				})
			} else {
				ui.Row(c).Fill().Gap(4).Body(func() {
					for i, p := range tb.panes {
						renderPane(p, i)
					}
				})
			}
		})
	})

	etch.App.WhenReady(func() {
		if _, err := etch.NewWindow(etch.WindowOptions{
			Title:           "Etch Multi-Pane Terminal",
			Width:           1120,
			Height:          720,
			BackgroundColor: "#1a1b26",
			Content:         rootView.Content(),
		}); err != nil {
			log.Fatal(err)
		}
		firstPane.ctrl.Focus()
	})
	log.Fatal(etch.App.Run())
}
