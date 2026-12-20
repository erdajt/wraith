package ui

import (
	"strings"
	"time"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/x/ansi"
	"github.com/erdajt/wraith/internal/plugin"
)

type hoodOrigin struct {
	owner          *conversation
	window         uint64
	x, y, columns  int
	sequence, pose int
	pane           windowRect
	width, height  int
}

type hoodHandoff struct {
	hoodOrigin
	start  time.Time
	serial uint64
	step   int
	pane   windowRect
}

type hoodTick struct {
	motion *hoodHandoff
	at     time.Time
}

const hoodInterval = time.Second / 30

var watchLanding = [...]int{14, 14, 15, 16, 0, 0}

func (m *hoodHandoff) next() tea.Cmd {
	due := m.start.Add(time.Duration(m.step+1) * hoodInterval)
	return tea.Tick(max(0, time.Until(due)), func(at time.Time) tea.Msg { return hoodTick{m, at} })
}

func (a *App) showHandoff() bool {
	m := a.handoff
	if m == nil {
		return false
	}
	pane, visible := a.hoodPane(m.hoodOrigin)
	c := a.shown
	return visible && pane == m.pane && m.owner == c && m.window == a.windowID && m.serial == c.streamSerial &&
		a.Config.Animations && c.busy && !c.streamStopped && c.partial.Content == "" &&
		(c.phase == "connecting" || c.phase == "thinking")
}

// hoodPane validates the native origin against current ownership and covers.
func (a *App) hoodPane(origin hoodOrigin) (windowRect, bool) {
	if origin.owner != a.shown || origin.window != a.windowID || origin.width != a.width || origin.height != a.height ||
		!a.Config.Animations || a.shown.popup != nil || a.shown.inspection != nil || a.pluginDialog != nil || a.editing || a.lent != nil {
		return windowRect{}, false
	}
	if _, custom := a.surfaceRegion("welcome"); custom {
		return windowRect{}, false
	}
	if _, _, completion := a.completions(); completion {
		return windowRect{}, false
	}

	var pane windowRect
	for _, place := range a.windowPlaces() {
		if place.id == origin.window {
			if view := a.windows[place.id]; view == nil || view.surface != nil {
				return windowRect{}, false
			}
			pane = place.windowRect
		} else if place.x < origin.x+origin.columns && place.x+place.width > origin.x &&
			place.y < origin.y+origin.columns*hoodHeight/hoodWidth/2 && place.y+place.height > origin.y {
			return windowRect{}, false
		}
	}
	return pane, pane.width > 0 && origin.x >= pane.x && origin.x+origin.columns <= pane.x+pane.width &&
		origin.y < pane.y+pane.height && origin.y+origin.columns*hoodHeight/hoodWidth/2 > pane.y
}

// reconcileHood makes an intervening owner, geometry or cover change permanent.
func (a *App) reconcileHood() {
	if a.lastHood.owner != nil {
		pane, valid := a.hoodPane(a.lastHood)
		if !valid || pane != a.lastHood.pane || a.shown.busy || len(a.shown.Session.Messages) != 0 {
			a.lastHood = hoodOrigin{}
		}
	}
	if a.handoff != nil && !a.showHandoff() {
		a.handoff = nil
	}
}

// only the handoff uses this clock. a late timer skips to the current pose.
func (a *App) advanceHood(tick hoodTick) tea.Cmd {
	m := a.handoff
	if m != tick.motion || m == nil {
		return nil
	}
	if !a.showHandoff() {
		a.handoff = nil
		return nil
	}

	m.step = max(m.step+1, int(tick.at.Sub(m.start)/hoodInterval))
	if m.step >= blinkAt+len(watchLanding) {
		m.owner.watchSince = a.frame
		a.handoff = nil
		return nil
	}
	if m.step >= blinkAt && a.pictures != nil && plugin.PicturesShown() {
		a.sendWatch(a.Config.Palette())
	}
	return m.next()
}

// compose against the transcript's own background and yield the entire mark if a stroke meets text.
func (m *hoodHandoff) paintRow(mark, content string, x, width int, p palette) (string, bool) {
	plain := ansi.Strip(mark)
	visible := strings.TrimLeft(plain, " ")
	if visible == "" {
		return "", true
	}
	left := len(plain) - len(visible)
	start := m.x - x + left
	if ansi.StringWidth(content) > start {
		return "", false
	}
	return base(p, fit(content, start)+ansi.Cut(mark, left, m.columns), width), true
}
