package ui

import (
	"fmt"
	"slices"
	"strings"

	"github.com/charmbracelet/x/ansi"
)

// menuFrame renders the active popup with bounded previews, input fields or menu choices.
func (a *App) menuFrame() []string {
	if a.popup.Kind == "approval" && a.proposal != nil {
		return a.approvalFrame()
	}

	p := a.Config.Palette()
	m := a.popup
	w := min(a.width-6, 90)
	height := min(a.height-8, 18)
	if m.Kind == "approval" || m.Kind == "modify-command" {
		height = min(a.height-4, 22)
	}

	if m.Reader != nil {
		content := []string{bold(p.Accent, clean(m.Title)), ink(p.Muted, m.Reader.Buffer.Status()) + tip(ink(p.Muted, " · "), "/ search · v select · y yank · f follow · e editor · r refresh · q close", p)}
		if !m.Record.ShareOutput || m.Record.OutputHidden {
			content[0] += tip(ink(p.Muted, " · "), a.Config.Keys["output_share"]+" share to agent", p)
		}
		if m.Record.Finished.IsZero() {
			content[0] += tip(ink(p.Muted, " · "), a.Config.Keys["job_cancel"]+" cancel", p)
		}
		content = append(content, m.Reader.lines(w-2, height-3, p)...)
		return frame(content, w, p, false, "", "")
	}

	content := []string{bold(p.Accent, clean(m.Title)), keyHints("j/k move · / search · enter select · esc close", p), ""}
	if m.Hints != "" {
		content[2] = keyHints(m.Hints, p)
	}
	if m.Kind == "modify-command" {
		content[1] = keyHints("enter sends · esc normal/return", p)
		content[2] = ink(p.Muted, "empty revision defers to the next prompt")
	}
	if m.Kind == "context-input" {
		content[1] = keyHints("enter saves · ctrl+u clears · esc normal/cancel", p)
		content[2] = ink(p.Second, "positive integer or auto · "+clean(a.Config.Provider+" / "+a.Session.Model))
	}
	if m.Kind == "settings" || m.Kind == "value" {
		content[1] = keyHints("j/k move · / search · "+a.Config.Keys["setting_help"]+" explain · enter select", p)
	}
	if m.Searching || m.Query != "" {
		content[1] = ink(p.Second, "/"+clean(m.Query)+"▏") + tip(ink(p.Second, " · "), "enter keeps filter · esc resets", p)
	}
	if content[1] == "" {
		// with tips off the row that names the keys is not there at all.
		content = slices.Delete(content, 1, 2)
	}

	preview := ""
	if (m.Kind == "approval" || m.Kind == "modify-command") && a.proposal != nil {
		preview = a.proposal.Resolved
		if a.proposal.Reason != "" {
			reason, _ := a.proposal.Variables.Expand(a.proposal.Reason)
			preview += "\nreason: " + reason
		}
		preview = clean(preview)
		preview = a.styleVariableSpans(preview, a.proposal.Variables.LiteralSpans(preview))
	}
	if m.Kind == "block-actions" {
		preview = a.expandStyled(clean(a.selectedBlock.Text))
	}
	if preview != "" {
		limit := max(2, height-len(content)-min(len(m.Items), 5)-2)
		lines := strings.Split(ansi.Hardwrap(preview, w-6, true), "\n")
		for _, line := range lines[:min(len(lines), limit)] {
			content = append(content, ink(p.Accent, line))
		}
		if len(lines) > limit {
			content = append(content, ink(p.Muted, "… use view full command"))
		}
	}

	if m.Input != nil {
		content = append(content, ink(p.Second, m.Input.Status()))
		r := &reader{Buffer: m.Input}
		content = append(content, r.lines(w-2, max(1, height-len(content)-1), p)...)
		return frame(content, w, p, false, "", "")
	}

	slots := max(1, height-1-len(content))
	start := max(0, m.Index-slots/2)
	start = min(start, max(0, len(m.Items)-slots))
	if len(m.Items) == 0 {
		content = append(content, ink(p.Muted, "nothing here yet"))
	}
	for i := start; i < len(m.Items) && len(content) < height-1; i++ {
		it := m.Items[i]
		label := clean(it.Label)
		if it.Detail != "" {
			label += "  ·  " + clean(it.Detail)
		}
		if (m.Kind == "leader" || m.Kind == "help") && it.Value != "" {
			label = bold(hintColor(it.Value, p), clean(it.Label)) + ink(p.Muted, "  ·  "+clean(it.Detail))
		}
		label = ansi.Truncate(label, w-6, "…")
		if i == m.Index {
			content = append(content, bold(p.Accent, "› "+label))
		} else {
			content = append(content, ink(p.FG, "  "+label))
		}
	}
	return frame(content, w, p, false, "", "")
}

// frame wraps content in a fixed-width border using themed or inherited colors.
func frame(content []string, w int, p palette, inherit bool, fg, bg string) []string {
	wrap := func(s string) string {
		if inherit {
			return reset + fit(s, w) + reset
		}
		return base(p, s, w)
	}
	rows := []string{wrap(ink(p.Border, "╭"+strings.Repeat("─", w-2)+"╮"))}
	for _, s := range content {
		rows = append(rows, wrap(ink(p.Border, "│")+"\x1b[0"+fg+bg+"m"+fit(s, w-2)+reset+ink(p.Border, "│")))
	}
	return append(rows, wrap(ink(p.Border, "╰"+strings.Repeat("─", w-2)+"╯")))
}

// terminalFrame renders a shell pane with its reader, staging and status overlays.
func (a *App) terminalFrame(index, w, h int) []string {
	p := a.Config.Palette()
	pane := a.panes[index]
	cfg := a.Config.Terminal
	fg, bg := "", ""
	if cfg.Foreground == "theme" {
		fg = color(p.FG, false)
	} else if cfg.Foreground != "inherit" {
		fg = color(cfg.Foreground, false)
	}
	if cfg.Background == "theme" {
		bg = color(p.BG, true)
	} else if cfg.Background != "inherit" {
		bg = color(cfg.Background, true)
	}

	lines := pane.Screen.Lines(a.focus == fmt.Sprintf("terminal%d", index) && pane.Pending == "", fg, bg)
	if pane.Reader != nil {
		lines = pane.Reader.lines(w-2, h-3, p)
		hint := "/ search · v select · y yank · r refresh · i shell"
		if !a.Config.Execution.AutoShare {
			hint = a.Config.Keys["output_share"] + " share to agent · " + hint
		}
		lines = append(lines, ink(p.Muted, pane.Reader.Buffer.Status())+tip(ink(p.Muted, " · "), hint, p))
	}

	if pane.Pending != "" {
		lines[len(lines)-2] = " " + keyHints("enter inserts · r tracked run · e edits · esc dismisses", p)
		lines[len(lines)-1] = ink(p.Accent, ansi.Truncate(pane.Pending, w-2, "…"))
	}

	if pane.Err != "" {
		lines[len(lines)-1] = ink(p.Warn, a.noticeText(pane.Err, p))
	}

	fgArg, bgArg := "", ""
	if fg != "" {
		fgArg = ";" + fg
	}
	if bg != "" {
		bgArg = ";" + bg
	}
	box := frame(lines, w, p, cfg.Background == "inherit", fgArg, bgArg)
	label := ink(p.Accent, " scratch shell") + tip(ink(p.Accent, " · "), a.Config.Keys["terminal_overlay"]+" toggle", p) + " "
	if index == 1 {
		label = ink(p.Accent, " side shell") + tip(ink(p.Accent, " · "), a.Config.Keys["terminal_split"]+" toggle", p) + " "
	}
	label = ansi.Truncate(label, w-3, "…")
	box[0] = reset + ink(p.Border, "╭─") + ink(p.Accent, label) + ink(p.Border, strings.Repeat("─", max(0, w-ansi.StringWidth(label)-3))+"╮") + reset
	return box[:min(h, len(box))]
}

// overlay composites a box over application rows without retaining covered background text.
func (a *App) overlay(rows, box []string, x, y int) {
	for i, line := range box {
		if y+i < 0 || y+i >= len(rows) {
			continue
		}
		w := ansi.StringWidth(line)
		left := fit(ansi.Cut(rows[y+i], 0, max(0, x)), max(0, x))
		right := fit(ansi.Cut(rows[y+i], x+w, a.width), max(0, a.width-x-w))
		rows[y+i] = left + reset + line + reset + right
	}
}
