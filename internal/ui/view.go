package ui

import (
	"fmt"
	"strings"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/x/ansi"
)

// View composes the workspace frame, including transcript, prompt, status bars and overlays.
// a waiting request stays in the status line until it is answered: a notice cannot overwrite it.
func (a *App) View() string {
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

	state := "offline"
	if a.connected {
		state = a.Config.Provider
	}
	if a.demo {
		state = "demo"
	}
	logo := bold(p.Accent, "  ◈ W R A I T H") + ink(p.Muted, "  /  "+state)
	if place := a.place(); place != "" {
		logo += ink(p.Muted, "  /  ") + bold(p.Second, ansi.Truncate(clean(place), max(12, w-60), "…"))
	}
	mode, focused := a.modeName(), a.focus
	if _, shell := a.shell(); shell != nil {
		focused = clean(shell.Name)
	}
	right := ink(p.Second, mode) + ink(p.Muted, "  "+focused+"  ")
	taken, own := a.surfaceRegion("status")
	stated := func(line, room int) string {
		if line >= len(taken.Lines) || taken.Lines[line] == "" {
			return ""
		}
		return ansi.Truncate(styledSurfaceLine(taken.Lines[line], line, taken.Spans, p), max(0, room), "…") + reset + "  "
	}
	if own {
		right = stated(0, w-ansi.StringWidth(logo)-3)
	}
	rows[0] = base(p, logo+strings.Repeat(" ", max(1, w-ansi.StringWidth(logo)-ansi.StringWidth(right)))+right, w)
	used := a.chatUsed()
	ratio := float64(used) / float64(a.contextLimit())
	bar := int(ratio * 12)
	bar = max(0, min(12, bar))
	barColor := p.Accent
	if ratio >= a.Config.Compact.Threshold {
		barColor = p.Warn
	}
	usage := ink(barColor, strings.Repeat("━", bar)) + ink(p.Border, strings.Repeat("─", 12-bar)) + ink(p.Muted, fmt.Sprintf(" ~%d/%dk", used, a.contextLimit()/1024))
	model := ink(p.Muted, "  ") + ink(p.FG, ansi.Truncate(clean(a.Session.Model), max(15, w-ansi.StringWidth(usage)-23), "…")) + ink(p.Second, "  think:"+a.Config.Thinking)
	if a.dangerous {
		model += ink(p.Warn, "  mode:dangerous")
	} else {
		model += ink(p.Second, "  mode:"+a.Config.Execution.Mode)
	}
	if own {
		usage = strings.TrimSuffix(stated(1, w/2-2), "  ")
		model = ink(p.Muted, "  ") + ink(p.FG, ansi.Truncate(clean(a.Session.Model), max(15, w-ansi.StringWidth(usage)-6), "…"))
	}
	rows[1] = base(p, model+strings.Repeat(" ", max(1, w-ansi.StringWidth(model)-ansi.StringWidth(usage)-2))+usage, w)
	rows[2] = base(p, ink(p.Border, strings.Repeat("─", w)), w)
	a.drawConversations(rows, p)

	inputY := g.prompt.y
	if strip := g.activityRows; strip > 0 {
		region, _ := a.surfaceRegion("activity")
		for y, line := range regionLines(region, mainW-2, strip, p) {
			rows[g.activityRow+y] = base(p, " "+line, mainW) + base(p, "", w-mainW)
		}
	}
	label := " prompt "
	if a.home != nil {
		label = " to " + ansi.Truncate(clean(a.named(a.shown)), 40, "…") + tip(" · ", a.Config.Keys["agent_previous"]+" "+a.Config.Keys["agent_next"]+" switch", p) + " "
	} else if a.focus == "chat" {
		label = " prompt" + tip(" · ", a.Config.Keys["focus"]+" focus", p) + " "
	}
	rows[inputY] = base(p, ink(p.Border, "╭─"+label+strings.Repeat("─", max(0, mainW-ansi.StringWidth(label)-3))+"╮"), mainW) + base(p, "", w-mainW)
	lines := a.promptLines(mainW - 4)
	if region, ok := a.surfaceRegion("prompt"); ok {
		lines = regionLines(region, mainW-4, g.promptRows, p)
	}
	for y := 0; y < g.promptRows; y++ {
		text := ""
		if y < len(lines) {
			text = lines[y]
		}
		rows[g.promptRow+y] = base(p, ink(p.Border, "│")+" "+fit(text, mainW-4)+" "+ink(p.Border, "│"), mainW) + base(p, "", w-mainW)
	}

	rows[inputY+g.prompt.height-1] = base(p, ink(p.Border, "╰"+strings.Repeat("─", mainW-2)+"╯"), mainW) + base(p, "", w-mainW)
	status := a.noticeText(a.notice, p)
	if waiting := a.waiting(); waiting != "" {
		status = waiting + " waiting" + tip(" · ", "/pending opens it now", p)
		if a.notice != "" {
			status += " · " + a.noticeText(a.notice, p)
		}
	}
	if a.loading {
		frames := []string{"⠋", "⠙", "⠹", "⠸", "⠼", "⠴", "⠦", "⠧", "⠇", "⠏"}
		status = frames[a.frame%len(frames)] + " loading model · " + a.Session.Model
	}
	if a.busy {
		frames := []string{"⠋", "⠙", "⠹", "⠸", "⠼", "⠴", "⠦", "⠧", "⠇", "⠏"}
		status = frames[a.frame%len(frames)] + " " + a.phase + tip(" · ", a.Config.Keys["cancel"]+" cancels", p)
		if len(a.queued) > 0 {
			status += fmt.Sprintf(" · %d queued", len(a.queued))
		}
	}
	rows[g.noticeRow] = base(p, "  "+ink(p.Accent, ansi.Truncate(status, w-4, "…")), w)
	footer := "  " + keyHints(a.Config.Keys["send"]+" send · "+a.Config.Keys["focus"]+" focus · : commands · /help help · "+a.Config.Keys["quit"]+" quit", p)
	if a.commandMode {
		footer = "  :" + clean(a.command) + "▏"
	} else if a.searchMode {
		footer = "  /" + clean(a.command) + "▏"
	}
	rows[g.commandRow] = base(p, ink(p.Muted, fit(footer, w)), w)
	rows[g.footerRow] = base(p, ink(p.Border, "  "+clean(a.Session.Title)+"  ·  "+a.Session.ID[:8]), w)

	a.drawSurfaceRegions(rows, p)
	a.drawScreenFloats(rows, p)

	if a.popup == nil {
		if box := a.completionFrame(); len(box) > 0 {
			a.overlay(rows, box, 2, inputY-len(box))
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
		if a.proposal != nil && (a.popup.Kind == "approval" || a.popup.Kind == "modify-command" || a.popup.Kind == "command-preview") || a.popup.Kind == "change" || a.popup.Kind == "change-preview" || a.popup.Kind == "read" || a.popup.Kind == "read-preview" {
			for i := range rows {
				rows[i] = base(p, "", w)
			}
			rows[0] = base(p, ink(p.Muted, "  WRAITH · "+a.Config.Provider), w)
		}
		box := a.menuFrame()
		a.overlay(rows, box, (w-ansi.StringWidth(box[0]))/2, (a.height-len(box))/2)
		return nil
	})
	return strings.Join(rows, "\n")
}
