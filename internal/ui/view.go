package ui

import (
	"fmt"
	"slices"
	"strings"
	"time"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/x/ansi"
)

// View composes the workspace frame, including transcript, prompt, status bars and overlays.
// a waiting request stays in the status line until it is answered: a notice cannot overwrite it.
func (a *App) View() string {
	var output string
	a.within(a.shown, func() tea.Cmd {
		output = a.view()
		return nil
	})
	return output
}

func (a *App) view() string {
	a.promptFrame = promptFrame{}
	a.regionFrame = nil
	a.mouseFrame, a.mouseLayout = nil, nil
	defer a.finishMouseFrame()
	a.lastEmblem = emblemOrigin{}
	defer a.reconcileEmblem()
	p := a.Config.Palette()
	if a.width < 50 || a.height < 18 {
		return "wraith needs a terminal at least 50 columns × 18 rows.\nresize the terminal" + tip(" · ", a.Config.Keys["quit"]+" quit", p)
	}
	if a.onScreen() && a.inspection != nil {
		return strings.Join(a.previewFrame(a.inspection), "\n")
	}

	w := a.width
	mainW := a.mainWidth()
	g := a.geometry()
	rows := make([]string, a.height)
	for i := range rows {
		rows[i] = base(p, "", w)
	}

	rows[0] = a.headerLine(p, w)
	a.mouseLayout = a.windowPlaces()
	fading := a.drawConversations(rows, p)

	if strip := g.activityRows; strip > 0 {
		region, _ := a.surfaceRegion("activity")
		for y, line := range regionLines(region, mainW-2, strip, p) {
			rows[g.activityRow+y] = base(p, " "+line, mainW) + base(p, "", w-mainW)
		}
	}

	frame := a.drawPrompt(rows, g, p)
	if region, ok := a.surfaceRegion("prompt"); ok {
		a.overlay(rows, regionLines(region, g.promptText.width, g.promptText.height, p), g.promptText.x, g.promptText.y)
	}

	if long := a.longNotice(); g.noticeRow >= 0 && len(long) > 0 {
		for y, line := range long {
			rows[g.noticeRow+y] = base(p, "  "+ink(p.Accent, a.noticeText(line, p)), w)
		}
	} else if g.noticeRow >= 0 {
		notice, from, to := a.workspaceNotice(p, fading)
		clipped := ansi.Truncate(notice, w-4, "…")
		if ansi.StringWidth(notice) > w-4 {
			to = min(to, ansi.StringWidth(clipped)-1)
		}
		if from >= 0 && to > from {
			text := ansi.Strip(ansi.Cut(clipped, from, to))
			text = "\x1b[" + color(p.Accent, false) + "m" + shine(text, a.shineFrame(true), p.Accent, p)
			clipped = ansi.Cut(clipped, 0, from) + text + ansi.Cut(clipped, to, ansi.StringWidth(clipped))
		}
		rows[g.noticeRow] = base(p, "  "+ink(p.Accent, clipped), w)
	}
	if g.commandRow >= 0 {
		footer := "  " + keyHints(a.Config.Keys["send"]+" send · "+a.Config.Keys["focus"]+" focus · : commands · /help help · "+a.Config.Keys["quit"]+" quit", p)
		if typed, typing := a.typing(); typing {
			footer = "  " + commandLine(typed, w-2)
		}
		rows[g.commandRow] = base(p, ink(p.Muted, fit(footer, w)), w)
	}

	a.drawSurfaceRegions(rows, p)
	a.drawScreenFloats(rows, p)

	if a.popup == nil {
		if box := a.completionFrame(); len(box) > 0 {
			a.overlay(rows, box, 2, g.chromeTop-len(box))
		}
	}

	if a.pluginDialog != nil {
		box := a.pluginDialogFrame()
		if len(box) > 0 {
			a.overlay(rows, box, (w-ansi.StringWidth(box[0]))/2, (a.height-len(box))/2)
		}
	}
	a.within(a.lent, func() tea.Cmd {
		if a.popup == nil {
			return nil
		}
		if a.popup.Asks != nil && a.popup.Asks.whole {
			for i := range rows {
				rows[i] = base(p, "", w)
			}
			rows[0] = base(p, ink(p.Muted, "  WRAITH · "+a.Config.Provider), w)
		}
		box := a.menuFrame()
		a.overlay(rows, box, (w-ansi.StringWidth(box[0]))/2, (a.height-len(box))/2)
		return nil
	})

	if a.promptControlsAvailable() {
		for i, control := range frame.controls {
			if a.screenRectCovered(windowRect{control.x, control.y, control.width, 1}) {
				frame.controls[i] = promptControl{}
			}
		}
		a.promptFrame = frame
	}
	a.regionFrame = slices.DeleteFunc(a.regionFrame, func(hit regionHit) bool { return !a.validRegionHit(hit) })
	return strings.Join(rows, "\n")
}

// longNotice is a notice that is wider than the screen in up to three rows, fewer where the screen is low. one that
// shares its row with work or with calls that wait stays in that row.
func (a *App) longNotice() []string {
	v, most := a.shown, min(3, (a.height-12)/4)
	if most < 2 || ansi.StringWidth(v.notice) <= a.width-4 || v.busy || a.loading || a.retained != "" || a.waiting() != "" || a.activity(v).fallback != "" {
		return nil
	}
	text := strings.ReplaceAll(clean(v.notice), "\n", " ")
	if !a.Config.Tips {
		text = untipped(text)
	}
	rows := strings.Split(ansi.Wrap(text, a.width-4, ""), "\n")
	if len(rows) > most {
		rows = append(rows[:most-1], ansi.Truncate(rows[most-1], a.width-5, "")+"…")
	}
	return rows
}

// workspaceNotice formats the shown conversation even while a background callback owns the loop.
func (a *App) workspaceNotice(p palette, fading bool) (string, int, int) {
	from, to := -1, -1
	activity := a.activity(a.shown)
	said := a.shown.notice
	if a.retained != "" && (said == "" || activity.active && said == a.shown.phase) {
		said = a.retained
	} else if a.retained != "" {
		said = a.retained + " · " + said
	}
	status := a.noticeText(said, p)
	waiting := a.waiting()
	waitingText := ""
	if waiting != "" {
		waitingText = waiting + " waiting" + tip(" · ", "/pending opens it now", p)
		how := a.unresolved()
		if how != "" {
			waitingText = waiting + " waiting · " + how
		}
		status = waitingText
		if said != "" && said != how {
			status += " · " + a.noticeText(said, p)
		}
	}

	if a.loading {
		frames := []string{"⠋", "⠙", "⠹", "⠸", "⠼", "⠴", "⠦", "⠧", "⠇", "⠏"}
		status = frames[a.frame%len(frames)] + " loading model · " + a.shown.Session.Model
	}

	queued := ""
	if a.shown.busy && len(a.shown.queued) > 0 {
		queued = fmt.Sprintf(" · %d queued", len(a.shown.queued))
	}
	visible := activity.active || activity.fallback != "" && waiting == "" && !a.loading
	if visible {
		mark := a.workingMark(a.workingFrame(activity.active), p)
		if fading {
			mark = "   "
		}
		label := activity.text(a.shown)
		if a.shown.thinks() {
			label += " · " + spent(time.Since(a.shown.thinkingSince).Milliseconds())
		}
		status = mark + " " + label
		if activity.active {
			from = ansi.StringWidth(mark) + 1
			to = from + ansi.StringWidth(label)
			status += tip(" · ", a.Config.Keys["cancel"]+" cancels", p)
		}
	}

	if (a.loading || visible || queued != "") && said != "" && !(activity.active && said == a.shown.phase) {
		notice := a.noticeText(said, p)
		if queued != "" {
			notice = ansi.Truncate(notice, max(1, a.width-7-ansi.StringWidth(queued)), "…")
		}
		if !a.loading && !visible {
			status = waitingText
		}
		if status != "" {
			status = " · " + status
			if from >= 0 {
				shift := ansi.StringWidth(notice+queued) + 3
				from, to = from+shift, to+shift
			}
		}
		status = notice + queued + status
	} else if queued != "" {
		limit := max(1, a.width-4-ansi.StringWidth(queued))
		clipped := ansi.Truncate(status, limit, "…")
		if from >= 0 && ansi.StringWidth(status) > limit {
			to = min(to, ansi.StringWidth(clipped)-1)
		}
		status = clipped + queued
	}
	return status, from, to
}
