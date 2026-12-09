package ui

import (
	"fmt"
	"strings"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/x/ansi"
)

// View composes the workspace frame, including transcript, prompt, status bars and overlays.
func (a *App) View() string {
	p := a.Config.Palette()
	if a.width < 50 || a.height < 18 {
		return "wraith needs a terminal at least 50 columns × 18 rows.\nresize the terminal" + tip(" · ", a.Config.Keys["quit"]+" quit", p)
	}

	w := a.width
	mainW := a.mainWidth()
	bodyH := a.bodyHeight()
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
		// an agent's conversation is never mistaken for the user's own.
		logo += ink(p.Muted, "  /  ") + bold(p.Second, ansi.Truncate(clean(place), max(12, w-60), "…"))
	}
	mode := a.Prompt.Status()
	if a.focus == "chat" {
		mode = "NORMAL " + a.chatCount
		if a.visualMode != "" {
			mode = strings.ToUpper(a.visualMode)
		}
		if view := a.focusedSurfaceView(); view != nil {
			mode = view.reader.Buffer.Status()
		}
	}
	right := ink(p.Second, mode) + ink(p.Muted, "  "+a.focus+"  ")
	// an extension that says the workspace's state elsewhere takes the header's own away: the editing mode and
	// the focus, the thinking level, the execution mode and the context. its one or two lines stand at the right.
	taken, own := a.surfaceRegion("status")
	stated := func(line int) string {
		if line >= len(taken.Lines) || taken.Lines[line] == "" {
			return ""
		}
		return ansi.Truncate(styledSurfaceLine(taken.Lines[line], line, taken.Spans, p), max(0, w/2-2), "…") + reset + "  "
	}
	if own {
		right = stated(0)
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
		usage = strings.TrimSuffix(stated(1), "  ")
		model = ink(p.Muted, "  ") + ink(p.FG, ansi.Truncate(clean(a.Session.Model), max(15, w-ansi.StringWidth(usage)-6), "…"))
	}
	rows[1] = base(p, model+strings.Repeat(" ", max(1, w-ansi.StringWidth(model)-ansi.StringWidth(usage)-2))+usage, w)
	rows[2] = base(p, ink(p.Border, strings.Repeat("─", w)), w)
	a.drawConversations(rows, p)

	inputY := a.promptTop()
	if strip := a.activityHeight(); strip > 0 {
		region, _ := a.surfaceRegion("activity")
		for y, line := range regionLines(region, mainW-2, strip, p) {
			rows[3+bodyH+y] = base(p, " "+line, mainW) + base(p, "", w-mainW)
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
		lines = regionLines(region, mainW-4, 4, p)
	}
	for y := 0; y < 4; y++ {
		text := ""
		if y < len(lines) {
			text = lines[y]
		}
		rows[inputY+1+y] = base(p, ink(p.Border, "│")+" "+fit(text, mainW-4)+" "+ink(p.Border, "│"), mainW) + base(p, "", w-mainW)
	}

	rows[inputY+5] = base(p, ink(p.Border, "╰"+strings.Repeat("─", mainW-2)+"╯"), mainW) + base(p, "", w-mainW)
	status := a.noticeText(a.notice, p)
	if waiting := a.waiting(); waiting != "" {
		// shown until the request is answered, so it cannot be overwritten like an ordinary notice.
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
	rows[a.height-3] = base(p, "  "+ink(p.Accent, ansi.Truncate(status, w-4, "…")), w)
	footer := "  " + keyHints(a.Config.Keys["send"]+" send · "+a.Config.Keys["focus"]+" focus · : commands · /help help · "+a.Config.Keys["quit"]+" quit", p)
	if a.commandMode {
		footer = "  :" + clean(a.command) + "▏"
	} else if a.searchMode {
		footer = "  /" + clean(a.command) + "▏"
	}
	rows[a.height-2] = base(p, ink(p.Muted, fit(footer, w)), w)
	rows[a.height-1] = base(p, ink(p.Border, "  "+clean(a.Session.Title)+"  ·  "+a.Session.ID[:8]), w)

	a.drawSurfaceRegions(rows, p)

	if pane := a.panes[1]; pane != nil && pane.Visible {
		pw, ph := a.paneSize(1)
		a.overlay(rows, a.terminalFrame(1, pw, ph), w-pw, 3)
	}
	if pane := a.panes[0]; pane != nil && pane.Visible {
		pw, ph := a.paneSize(0)
		a.overlay(rows, a.terminalFrame(0, pw, ph), (w-pw)/2, (a.height-ph)/2)
	}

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
		if a.proposal != nil && (a.popup.Kind == "approval" || a.popup.Kind == "modify-command" || a.popup.Kind == "command-preview") {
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
