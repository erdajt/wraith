package ui

import (
	"slices"
	"strings"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/erdajt/wraith/internal/diff"
)

const previewCommandLimit = 64
const previewSplitWidth = 80

type preview struct {
	draft            draftRef
	actions          [2]previewAction
	latest           draftProjection
	beforeField      string
	pending, follow  bool
	status           string
	readers          [2]*reader
	lines            [2][]int
	changed          [2]map[int]bool
	active, offset   int
	keepOffset       bool
	command, failure string
	commandMode      bool
	proposal         *proposal
	call             *toolCall
	result           *toolReplyMsg
}

func (a *App) showPreview(kind, title, text string) {
	p := &preview{proposal: a.proposal, call: a.made()}
	if a.made() != nil {
		p.result = a.made().result
	}
	p.readers[0] = newReader(text)
	m := &menu{Kind: kind, Title: title, Back: a.popup, Preview: p}
	if a.popup != nil {
		m.Asks = a.popup.Asks
	}
	a.popup = m
}

func (a *App) showDiff(title, before, after string) {
	a.showPreview("change-preview", title, before)
	p := a.popup.Preview
	p.readers[1], p.active = newReader(after), 1
	p.align()
}

func (p *preview) align() {
	p.lines = [2][]int{}
	p.changed = [2]map[int]bool{{}, {}}
	for _, row := range diff.Aligned(p.readers[0].Buffer.String(), p.readers[1].Buffer.String()) {
		for side, index := range []int{row.Before, row.After} {
			p.lines[side] = append(p.lines[side], index)
			if index >= 0 && row.Changed {
				p.changed[side][index] = true
			}
		}
	}
}

// returning restores presentation only while the original request still owns it.
func (a *App) closePreview(m *menu) tea.Cmd {
	if m != nil && a.onScreen() && a.inspection == m {
		a.inspection = nil
		return a.openHeld(false)
	}
	if m == nil || m.Preview == nil || a.popup != m {
		return nil
	}

	p := m.Preview
	a.popup = nil

	if m.Kind == "fork-draft-preview" {
		if m.Back != nil {
			if _, ok := a.forkTarget(m.Back.Fork); ok {
				a.popup = m.Back
			}
		}
		return nil
	}

	if m.Asks.asksFor() != nil || p.proposal != nil && p.proposal == a.proposal || p.call != nil && p.call == a.made() && p.result == a.made().result {
		a.popup = m.Back
	}
	return nil
}

func (a *App) previewKey(m *menu, k tea.KeyMsg) tea.Cmd {
	if k.Paste {
		return nil
	}
	p := m.Preview
	r := p.readers[p.active]
	key := k.String()
	if p.draft.attempt != nil {
		for _, reason := range []string{"reject", "revise"} {
			if key == a.Config.Keys["preview_"+reason] && a.previewDecisionKey(p, k) {
				return a.decideDraft(m, p.draft, reason)
			}
		}
		if key == a.Config.Keys["output_follow"] && r.Buffer.Mode == "normal" && r.Buffer.Pending == "" && r.Buffer.Count == "" && r.Buffer.OperatorCount == "" && !p.commandMode {
			p.follow = !p.follow
			if p.follow {
				a.flushInspection()
				p.tail()
			}
			return nil
		}
		p.follow = false
	}
	if p.commandMode {
		switch key {
		case "esc":
			p.commandMode, p.command = false, ""
		case "backspace":
			text := []rune(p.command)
			if len(text) > 0 {
				p.command = string(text[:len(text)-1])
			}
		case "enter":
			p.commandMode = false
			if p.command == "q" || p.command == "quit" {
				return a.closePreview(m)
			}
			p.failure = "unknown preview command · :q returns"
			p.command = ""
		default:
			if k.Type == tea.KeyRunes && !k.Paste && len([]rune(p.command))+len(k.Runes) <= previewCommandLimit {
				p.command += string(k.Runes)
			}
		}
		return nil
	}
	if r.Buffer.Mode == "normal" && r.Buffer.Pending == "" && r.Buffer.Count == "" && r.Buffer.OperatorCount == "" {
		switch key {
		case ":":
			p.commandMode, p.failure = true, ""
			return nil
		case "i":
			return nil
		case "tab":
			if p.readers[1] != nil {
				row := p.cursorRow()
				p.active = 1 - p.active
				mapped := p.lines[p.active]
				for row < len(mapped)-1 && mapped[row] < 0 {
					row++
				}
				for row > 0 && mapped[row] < 0 {
					row--
				}
				b := p.readers[p.active].Buffer
				parts := strings.Split(b.String(), "\n")
				b.Pos = len([]rune(strings.Join(parts[:mapped[row]], "\n")))
				if mapped[row] > 0 {
					b.Pos++
				}
				p.keepOffset = true
			}
			return nil
		}
	}
	p.keepOffset = false
	text, exit := r.key(k, max(1, a.height-3))
	if exit {
		return a.closePreview(m)
	}
	if text != "" {
		return a.copyText(text, r.Buffer.Linewise)
	}
	return nil
}

func (p *preview) cursorRow() int {
	b := p.readers[p.active].Buffer
	source := strings.Count(string(b.Text[:min(b.Pos, len(b.Text))]), "\n")
	if p.lines[p.active] == nil {
		return source
	}
	return max(0, slices.Index(p.lines[p.active], source))
}

func (a *App) previewFrame(m *menu) []string {
	palette := a.Config.Palette()
	p := m.Preview
	w, height := a.width, max(1, a.height-3)
	title := m.Title
	if p.draft.attempt != nil {
		status := p.status
		if status == "" {
			status = "generating"
		}
		title = strings.TrimRight(fit(clean(title), max(0, w-len(status)-5)), " ") + " · " + status
	}
	out := []string{base(palette, bold(palette.Accent, "  "+clean(title)), w)}
	label := [2]string{"before", "after"}
	label[p.active] += " · active"
	if p.readers[1] == nil {
		out = append(out, base(palette, ink(palette.Muted, "  preview"), w))
		out = append(out, p.readers[0].lines(w, height, palette)...)
	} else {
		row := p.cursorRow()
		if !p.keepOffset {
			if row < p.offset {
				p.offset = row
			}
			if row >= p.offset+height {
				p.offset = row - height + 1
			}
		}
		p.offset = max(0, min(p.offset, max(0, len(p.lines[0])-height)))
		draw := func(side, width int) []string {
			r := p.readers[side]
			r.Offset = p.offset
			rendered := r.projectedLines(max(1, width-2), height, palette, side == p.active, func(i int, text string) string {
				text = expandTabs(text, 0)
				if p.changed[side][i] {
					return []string{"\x1b[31m", "\x1b[32m"}[side] + text + reset
				}
				return ink(palette.FG, text)
			}, p.lines[side])
			for i := range rendered {
				marker := "  "
				if row := p.offset + i; row < len(p.lines[side]) && p.changed[side][p.lines[side][row]] {
					marker = []string{"\x1b[31m- ", "\x1b[32m+ "}[side] + reset
				}
				rendered[i] = marker + rendered[i]
			}
			return rendered
		}
		if w < previewSplitWidth {
			out = append(out, base(palette, ink(palette.Muted, "  "+label[p.active]+" · tab switches side"), w))
			out = append(out, draw(p.active, w)...)
		} else {
			leftW := (w - 1) / 2
			rightW := w - leftW - 1
			out = append(out, fit("  "+label[0], leftW)+"│"+fit("  "+label[1], rightW))
			left, right := draw(0, leftW), draw(1, rightW)
			for i := range left {
				out = append(out, left[i]+ink(palette.Border, "│")+right[i])
			}
		}
	}
	status := p.readers[p.active].Buffer.Status() + " · / search · v/V select · y yank · tab side · :q return"
	if p.draft.attempt != nil {
		follow := "off"
		if p.follow {
			follow = "on"
		}
		status = a.Config.Keys["output_follow"] + " follow " + follow + " · " + status
	}
	if p.failure != "" {
		status = p.failure
	}
	if p.commandMode {
		status = ":" + p.command + "▏"
	}
	if p.pending {
		status = "updates waiting · " + status
	}
	return append(out, base(palette, ink(palette.Second, clean(a.draftFooter(p, status))), w))
}
