package ui

import (
	"strconv"
	"strings"

	tea "github.com/charmbracelet/bubbletea"
)

type promptControl struct{ x, y, width, edge int }

type promptFrameShape struct {
	rect, content                     windowRect
	width, height, wrap, start, total int
}

type promptFrame struct {
	identity promptIdentity
	shape    promptFrameShape
	controls [2]promptControl
}

func (a *App) promptShape(g workspaceGeometry) promptFrameShape {
	return promptFrameShape{g.prompt, g.promptText, a.width, a.height, g.input.width, g.input.start, g.input.total}
}

func (a *App) drawPrompt(rows []string, g workspaceGeometry, p palette) promptFrame {
	if g.promptText.y > g.prompt.y {
		border := p.Border
		if a.focus == "prompt" && !a.commandMode && !a.searchMode {
			border = p.Accent
		}
		line := strings.Repeat("─", g.promptText.width)
		rows[g.prompt.y] = base(p, ink(border, "┌"+line+"┐"), a.width)
		rows[g.prompt.y+g.prompt.height-1] = base(p, ink(border, "└"+line+"┘"), a.width)
		for y := g.promptText.y; y < g.promptText.y+g.promptText.height; y++ {
			rows[y] = base(p, ink(border, "│")+strings.Repeat(" ", g.promptText.width)+ink(border, "│"), a.width)
		}
	}

	v := g.input
	if len(v.rows) == 0 {
		return promptFrame{}
	}

	frame := promptFrame{identity: a.promptIdentity(), shape: a.promptShape(g)}
	frame.identity.text = a.promptCache.text
	for y, row := range v.rows {
		a.overlay(rows, []string{base(p, row.text, g.promptText.width)}, g.promptText.x, g.promptText.y+y)
	}

	labels := [2]string{}
	if v.start > 0 {
		labels[0] = "↑" + strconv.Itoa(v.start)
	}
	if below := v.total - v.start - v.height; below > 0 {
		labels[1] = "↓" + strconv.Itoa(below)
	}

	for i, label := range labels {
		if label == "" {
			continue
		}

		width, y := len([]rune(label)), g.promptText.y
		x := g.promptText.x + g.promptText.width - width
		if i == 1 {
			y += v.height - 1
		} else if v.height == 1 && labels[1] != "" {
			x -= len([]rune(labels[1])) + 1
		}

		a.overlay(rows, []string{base(p, ink(p.Second, label), width)}, x, y)
		frame.controls[i] = promptControl{x, y, width, 2*i - 1}
	}
	return frame
}

func (a *App) promptControlsAvailable() bool {
	_, owned := a.surfaceRegion("prompt")
	return !owned && a.width >= 50 && a.height >= 18 && a.onScreen() && a.shown.inspection == nil &&
		!a.editing && a.popup == nil && a.lent == nil && a.pluginDialog == nil && !a.deciding()
}

func (a *App) screenRectCovered(c windowRect) bool {
	if c.width == 0 {
		return false
	}

	for _, place := range a.windowPlaces() {
		if a.overScreen(place.id) && c.y < place.y+place.height && c.y+c.height > place.y && c.x < place.x+place.width && c.x+c.width > place.x {
			return true
		}
	}
	return false
}

func (a *App) promptMouse(m tea.MouseMsg) bool {
	if m.Action != tea.MouseActionPress || m.Button != tea.MouseButtonLeft {
		return false
	}

	f := a.promptFrame
	for _, c := range f.controls {
		if c.width == 0 || m.Y != c.y || m.X < c.x || m.X >= c.x+c.width {
			continue
		}

		if a.screenRectCovered(windowRect{m.X, m.Y, 1, 1}) {
			return false
		}

		if a.Config.Appearance.Mouse && a.promptControlsAvailable() && f.identity.matches(a.promptIdentity()) && f.shape == a.promptShape(a.geometry()) && !a.screenRectCovered(windowRect{c.x, c.y, c.width, 1}) {
			a.scrollPrompt(c.edge)
		}
		return true
	}
	return false
}
