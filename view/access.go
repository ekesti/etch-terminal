package view

import (
	"fmt"
	"strings"

	"ekesti.dev/etch/gfx/geom"
	"ekesti.dev/etch/sys/input"
	"ekesti.dev/etch/ui"
)

// termAccess exposes virtual accessibility line nodes for the visible terminal
// viewport rows without mounting one L2 Node per row or cell.
type termAccess struct {
	ctrl *termCtrl
}

var (
	_ ui.AccessProvider        = (*termAccess)(nil)
	_ ui.AccessFocusedProvider = (*termAccess)(nil)
)

func (a *termAccess) AccessChildCount() int {
	if a == nil || a.ctrl == nil || a.ctrl.eng == nil {
		return 0
	}
	a.ctrl.refreshSnapshot()
	return a.ctrl.snap.Rows
}

func (a *termAccess) AccessChild(index int) ui.AccessChild {
	if a == nil || a.ctrl == nil || a.ctrl.eng == nil {
		return ui.AccessChild{}
	}
	a.ctrl.refreshSnapshot()
	snap := &a.ctrl.snap
	if index < 0 || index >= snap.Rows {
		return ui.AccessChild{}
	}
	cells := snap.Row(index)
	var sb strings.Builder
	sb.Grow(len(cells))
	for _, cell := range cells {
		if cell.Continuation {
			continue
		}
		if cell.Content == "" {
			sb.WriteByte(' ')
		} else {
			sb.WriteString(cell.Content)
		}
	}
	lineText := strings.TrimRight(sb.String(), " ")
	pad := a.ctrl.padding()
	y := float64(pad.Top) + float64(index)*float64(a.ctrl.cellH)
	w := float64(max(float32(snap.Cols)*a.ctrl.charW, 1))
	return ui.AccessChild{
		Access: ui.Access{
			Role:  input.RoleText,
			Label: fmt.Sprintf("Row %d", index+1),
			Value: lineText,
		},
		Bounds: geom.RectF{
			X: float64(pad.Left),
			Y: y,
			W: w,
			H: float64(max(a.ctrl.cellH, 1)),
		},
	}
}

func (a *termAccess) AccessFocusedChild() (int, bool) {
	if a == nil || a.ctrl == nil || a.ctrl.eng == nil {
		return 0, false
	}
	a.ctrl.refreshSnapshot()
	_, viewRow, visible := a.ctrl.snap.VisibleCursor()
	if !visible || viewRow < 0 || viewRow >= a.ctrl.snap.Rows {
		return 0, false
	}
	return viewRow, true
}

func (a *termAccess) AccessAction(_ int, action input.AccessActionKind, _ input.AccessActionEvent) bool {
	if a == nil || a.ctrl == nil {
		return false
	}
	if action == input.AccessFocus || action == input.AccessPress {
		a.ctrl.rootRef.Focus()
		return true
	}
	return false
}
