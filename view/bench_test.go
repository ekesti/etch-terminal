package view_test

import (
	"fmt"
	"strings"
	"testing"
	"time"

	"ekesti.dev/etch-terminal/view"
	"ekesti.dev/etch-terminal/vt"
	"ekesti.dev/etch/ui"
	"ekesti.dev/etch/ui/uitest"
)

func makePopulatedTerminal(cols, rows, lines int) *vt.Terminal {
	term := vt.New(vt.Options{
		Cols:            cols,
		Rows:            rows,
		ScrollbackLines: max(lines+100, 1000),
	})
	var sb strings.Builder
	sb.Grow(lines * 64)
	for i := range lines {
		fmt.Fprintf(&sb, "\x1b[32muser@host\x1b[0m:\x1b[34m~/proj\x1b[0m$ log entry %05d \x1b[33mstatus=OK\x1b[0m latency=%dms\r\n", i, i%97)
	}
	_, _ = term.Write([]byte(sb.String()))
	return term
}

func BenchmarkRenderSteadyFrame(b *testing.B) {
	term := makePopulatedTerminal(100, 32, 60)
	defer term.Close()

	var ctrl view.TerminalController
	tv, err := uitest.NewTestRoot(func(c *ui.Ctx) {
		ui.Box(c).Fill().Body(func() {
			view.Terminal(c, term, view.TerminalOpts{
				Controller:         &ctrl,
				DisableCursorBlink: true,
			}).Fill()
		})
	}, uitest.TestRootOpts{
		Width:   900,
		Height:  600,
		Backend: uitest.BackendNoop,
	})
	if err != nil {
		b.Fatalf("NewTestRoot: %v", err)
	}
	defer tv.Close()
	tv.StepFrame(16 * time.Millisecond)

	b.ResetTimer()
	for range b.N {
		ctrl.Refresh()
		tv.StepFrame(16 * time.Millisecond)
	}
}

func BenchmarkRenderDirtyRow(b *testing.B) {
	term := makePopulatedTerminal(100, 32, 60)
	defer term.Close()

	var ctrl view.TerminalController
	tv, err := uitest.NewTestRoot(func(c *ui.Ctx) {
		ui.Box(c).Fill().Body(func() {
			view.Terminal(c, term, view.TerminalOpts{
				Controller:         &ctrl,
				DisableCursorBlink: true,
			}).Fill()
		})
	}, uitest.TestRootOpts{
		Width:   900,
		Height:  600,
		Backend: uitest.BackendNoop,
	})
	if err != nil {
		b.Fatalf("NewTestRoot: %v", err)
	}
	defer tv.Close()
	tv.StepFrame(16 * time.Millisecond)

	b.ResetTimer()
	for i := range b.N {
		fmt.Fprintf(term, "\x1b[1;1H\x1b[2K\x1b[36mframe %08d\x1b[0m steady status bar", i)
		ctrl.Refresh()
		tv.StepFrame(16 * time.Millisecond)
	}
}

func BenchmarkRenderScrollFrame(b *testing.B) {
	term := makePopulatedTerminal(100, 32, 1200)
	defer term.Close()

	var ctrl view.TerminalController
	tv, err := uitest.NewTestRoot(func(c *ui.Ctx) {
		ui.Box(c).Fill().Body(func() {
			view.Terminal(c, term, view.TerminalOpts{
				Controller:         &ctrl,
				DisableCursorBlink: true,
			}).Fill()
		})
	}, uitest.TestRootOpts{
		Width:   900,
		Height:  600,
		Backend: uitest.BackendNoop,
	})
	if err != nil {
		b.Fatalf("NewTestRoot: %v", err)
	}
	defer tv.Close()
	tv.StepFrame(16 * time.Millisecond)

	maxOff := max(ctrl.ScrollbackLen(), 1)
	b.ResetTimer()
	for i := range b.N {
		ctrl.ScrollTo((i * 3) % maxOff)
		tv.StepFrame(16 * time.Millisecond)
	}
}
