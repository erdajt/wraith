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
}

type hoodHandoff struct {
	hoodOrigin
	start  time.Time
	serial uint64
	step   int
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
	c := a.shown
	return m != nil && m.owner == c && m.window == a.windowID && m.serial == c.streamSerial &&
		a.Config.Animations && c.busy && !c.streamStopped && c.partial.Content == "" &&
		(c.phase == "connecting" || c.phase == "thinking")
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
func (m *hoodHandoff) paintRow(mark, content string, width int, p palette) (string, bool) {
	plain := ansi.Strip(mark)
	visible := strings.TrimLeft(plain, " ")
	if visible == "" {
		return "", true
	}
	left := len(plain) - len(visible)
	start := m.x + left
	if ansi.StringWidth(content) > start {
		return "", false
	}
	return base(p, fit(content, start)+ansi.Cut(mark, left, m.columns), width), true
}
