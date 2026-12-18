package ui

import (
	"fmt"
	"slices"
	"strings"
	"time"
	"unicode"

	"github.com/erdajt/wraith/internal/markdown"
	"github.com/erdajt/wraith/internal/session"
	"github.com/mattn/go-runewidth"
)

type rendered struct {
	Draft        draftRef
	Part         int
	Spans        []markdown.Span
	Block        int
	Thinking     bool
	Text         string
	Message      int
	Section      string
	Source, Cell int
	Indent       int
}

// transcript renders conversation rows with message, thinking and code-block metadata.
func (a *App) transcript(w int) []rendered {
	return a.windowTranscript(a.conversationView, w, a.focus == "chat")
}

// windowTranscript renders one view without borrowing another window's navigation state.
// only thinking is drawn muted, whatever follows the assistant's text; only its fences are numbered for /blocks.
// every queued row has its own source line, so a cursor resting on one stays there when the view is rebuilt.
// a wrapped row hangs under its text: its Indent is how many leading cells hold no source text, and its Cell the
// source cell of what follows them. a request that waits for the user in blocks mode is the last row.
func (a *App) windowTranscript(view *conversationView, w int, focused bool) []rendered {
	p := a.Config.Palette()
	if view.surface != nil {
		buffer := a.surfaceBuffers[view.surface.window.BufferID]
		rows := make([]rendered, len(buffer.Lines))
		for i, line := range buffer.Lines {
			rows[i] = rendered{Text: styledSurfaceLine(line, i, buffer.Spans, p), Message: -1, Block: -1, Section: "buffer", Source: i}
		}
		view.rows = rows
		return rows
	}
	var out []rendered
	section, sourceLine, sourceCell, hang := "summary-header", 0, 0, 0
	add := func(text string, index int) {
		rows, cells := markdown.Hung(text, w, hang)
		for n, line := range rows {
			if section == "thinking" {
				line = ink(p.Muted, line)
			}
			indent := 0
			if n > 0 && cells[n] >= hang && strings.HasPrefix(line, strings.Repeat(" ", hang)) {
				indent = hang
			}
			out = append(out, rendered{Text: line, Message: index, Block: -1, Section: section, Source: sourceLine, Cell: sourceCell + cells[n], Indent: indent})
		}
	}

	if a.Session.Summary != "" {
		add(ink(p.Second, "◌ compacted memory")+tip(ink(p.Second, " · "), "/archives restores originals", p), -1)
		section = "summary"
		for i, line := range strings.Split(a.expandStyled(ink(p.Muted, clean(a.Session.Summary))), "\n") {
			sourceLine = i
			add(line, -1)
		}
		section, sourceLine = "summary-gap", 0
		add("", -1)
	}

	messages := append([]session.Message(nil), a.Session.Messages...)
	if a.busy && !a.compacting && !a.executing && a.partial.Role != "" {
		messages = append(messages, a.partial)
	}

	block, turns, before, last := 0, 0, "", -1
	gap := func() {
		section, sourceLine, sourceCell = "gap", 0, 0
		add("", last)
	}
	for i, m := range messages {
		if m.Notice() {
			if superseded(messages, i) {
				continue
			}
			activity := m.Activity()
			if activity.Directory != "" && activity.Directory != a.Variables.Redact(a.runDirectory()) {
				activity.Facts = append(activity.Facts, "directory: "+activity.Directory)
			}
			if why := reason(messages, i); why != "" {
				activity.Facts = append([]string{"reason: " + why}, activity.Facts...)
			}
			glyph := ink(p.Second, "⎿ ")
			if focused && view.selected == i {
				glyph = bold(p.Accent, "⎿ ")
			}
			section, sourceLine, sourceCell, hang = "activity", 0, 0, 4
			start := len(out)
			var detail []string
			headline := clean(activity.Headline)
			if a.activityOpen(i) {
				detail = append(slices.Clone(activity.Detail), activity.Facts...)
			} else if folded := len(activity.Detail); folded == 1 && !activity.Diff && !activity.Told {
				headline += " · +1 line"
			} else if folded > 1 && !activity.Diff && !activity.Told {
				headline += fmt.Sprintf(" · +%d lines", folded)
			}
			add("  "+glyph+a.expandStyled(ink(p.Muted, headline)), i)
			for j := start; j < len(out); j++ {
				out[j].Thinking = len(activity.Detail)+len(activity.Facts) > 0
			}
			section = "activity-detail"
			for n, line := range detail {
				sourceLine = n
				styled := ink(p.Muted, clean(line))
				if activity.Diff && n < len(activity.Detail) {
					styled = diffLine(p, clean(line))
				}
				add("    "+a.expandStyled(styled), i)
			}
			before, last, hang = "row", i, 0
			continue
		}

		label := "YOU"
		c := p.Accent
		if m.Role == "assistant" {
			label = "WRAITH"
			c = p.Second
		} else if m.Notice() {
			label = "NOTICE"
			c = p.Muted
		}

		marker := "◇"
		if focused && view.selected == i {
			marker = "◆"
		}

		meta := ""
		if m.Edited {
			meta += " · edited"
		}
		if m.Interrupted {
			meta += " · interrupted"
		}
		continued := continues(messages, i)
		drafts := a.liveDrafts(i)
		var content string
		if drafts != nil {
			content = mentioned(messages, drafts.prose)
		} else {
			content = display(messages, i)
		}
		if strings.TrimSpace(m.Thinking) == "" {
			m.Thinking = ""
		}
		if continued && content == "" && m.Thinking == "" && drafts == nil {
			continue
		}
		if before != "" {
			gap()
		}
		before, last = "text", i
		first := len(out)
		section, sourceLine, sourceCell = "header", 0, 0
		if !continued {
			turns++
			add(bold(c, marker+" "+label)+ink(p.Muted, fmt.Sprintf("  %02d%s", turns, meta)), i)
		}

		thinks := i == len(a.Session.Messages) && a.phase == "thinking" && !a.thinkingSince.IsZero()
		if m.Thinking == "" && (m.Thought > 0 || thinks) {
			section = "thinking-header"
			start := len(out)
			said := "◦ thought for " + spent(m.Thought)
			if thinks {
				said = "◦ thinking · " + spent(time.Since(a.thinkingSince).Milliseconds())
			}
			add(ink(p.Muted, said), i)
			for j := start; j < len(out); j++ {
				out[j].Thinking = true
			}
		}
		if m.Thinking != "" {
			expanded := a.thinkingOpen(i)
			arrow := "▸"
			if expanded {
				arrow = "▾"
			}
			section = "thinking-header"
			start := len(out)
			said := arrow + " thought · "
			if thinks {
				said = arrow + " thinking · " + spent(time.Since(a.thinkingSince).Milliseconds()) + " · "
			} else if m.Thought > 1 {
				said = arrow + " thought for " + spent(m.Thought) + " · "
			} else if i == len(a.Session.Messages) {
				said = arrow + " thinking · "
			}
			if !p.Tips {
				said = strings.TrimSuffix(said, " · ")
			}
			add(ink(p.Muted, said)+keyHints(a.Config.Keys["thinking_toggle"]+" or click to toggle", p), i)
			for j := start; j < len(out); j++ {
				out[j].Thinking = true
			}

			if expanded {
				section = "thinking"
				for n, line := range strings.Split(a.expandStyled(clean(m.Thinking)), "\n") {
					sourceLine = n
					add(ink(p.Muted, line), i)
				}
			}
		}

		var lines []markdown.Row
		if content != "" {
			if m.Role == "assistant" {
				lines, block = markdown.Render(clean(content), w, p, block, a.expandStyled)
			} else {
				lines, _ = markdown.Render(clean(content), w, p, -1, a.expandStyled)
			}
		}
		nextDraft, draftLine := 0, -1
		for _, line := range lines {
			if drafts != nil && !drafts.native {
				for nextDraft < len(drafts.sources) && drafts.sources[nextDraft].line <= line.Source {
					s := drafts.sources[nextDraft]
					out = append(out, a.draftRows(drafts, s, i, w)...)
					draftLine, nextDraft = s.line, nextDraft+1
				}
				if line.Source == draftLine {
					continue
				}
			}
			section, sourceLine, sourceCell = "body", line.Source, line.Cell
			if line.Region != "" {
				section += ":" + line.Region
			}
			start := len(out)
			add(line.Text, i)
			for j := start; j < len(out); j++ {
				out[j].Block = line.Block
				out[j].Spans = line.Spans
				out[j].Part = line.Part
				out[j].Indent = line.Indent
			}
		}
		if drafts != nil {
			for _, s := range drafts.sources[nextDraft:] {
				out = append(out, a.draftRows(drafts, s, i, w)...)
			}
			if drafts.omitted > 0 {
				section, sourceLine, sourceCell = "draft-limit", 0, 0
				add(ink(p.Muted, fmt.Sprintf("  %d further requests outside the preview limit", drafts.omitted)), i)
			}
		}
		if continued && meta != "" && len(out) > first {
			section, sourceLine, sourceCell = "meta", 0, 0
			add(ink(p.Muted, strings.TrimPrefix(meta, " · ")), i)
		}
	}
	if before != "" {
		gap()
	}
	section, sourceLine, sourceCell = "queued", 0, 0
	for _, text := range a.queued {
		add(ink(p.Muted, "◇ YOU  queued · sent with the next model call"), -1)
		sourceLine++
		for _, line := range strings.Split(clean(text), "\n") {
			add(ink(p.Muted, line), -1)
			sourceLine++
		}
		add("", -1)
		sourceLine++
	}
	section, sourceLine, sourceCell = "deferred", 0, 0
	for _, change := range a.deferred {
		add(ink(p.Muted, "◇ after this response · "+clean(change.said)), -1)
		sourceLine++
	}
	if a.quiet() {
		section, sourceLine, sourceCell, hang = "waiting", 0, 0, 4
		hint := " · waits for you · enter decides"
		if a.offered() != nil {
			hint = " · waits for you · enter edits · click or /pending decides"
		}
		add("  "+bold(p.Warn, "⎿ ")+ink(p.FG, clean(a.waits))+ink(p.Muted, hint), -1)
	}
	view.reflow(out)
	return out
}

// promptLines renders a four-row prompt viewport with cursor, selection and search highlighting.
func (a *App) promptLines(w int) []string {
	p := a.Config.Palette()
	b := a.Prompt
	var lines []string
	var line strings.Builder
	column := 0
	cursorRow := 0
	left, right := b.Selection()
	matches := make([]bool, len(b.Text))
	needle := []rune(b.SearchQuery())
	if len(needle) > 0 {
		for i := 0; i+len(needle) <= len(b.Text); i++ {
			if strings.EqualFold(string(b.Text[i:i+len(needle)]), string(needle)) {
				for j := i; j < i+len(needle); j++ {
					matches[j] = true
				}
			}
		}
	}

	for i := 0; i <= len(b.Text); i++ {
		r := ' '
		if i < len(b.Text) {
			r = b.Text[i]
		}
		cursor := a.focus == "prompt" && !a.commandMode && !a.searchMode && i == b.Pos
		if i == len(b.Text) && !cursor {
			break
		}

		if column >= w {
			lines = append(lines, line.String())
			line.Reset()
			column = 0
		}
		if cursor {
			cursorRow = len(lines)
		}

		if r == '\n' {
			if cursor {
				line.WriteString(cursorText(" ", 0, p))
			}
			lines = append(lines, line.String())
			line.Reset()
			column = 0
			continue
		}

		s := string(r)
		if r == '\t' {
			s = "    "
		}
		if unicode.IsControl(r) {
			s = ""
		}

		width := runewidth.StringWidth(s)
		if column+width > w {
			lines = append(lines, line.String())
			line.Reset()
			column = 0
			if cursor {
				cursorRow = len(lines)
			}
		}

		if cursor || (i >= left && i < right) {
			line.WriteString(cursorText(s, 0, p))
		} else if i < len(matches) && matches[i] {
			line.WriteString(highlightRange(s, 0, width, p.Warn, p))
		} else {
			line.WriteString(ink(p.FG, s))
		}
		column += width
	}
	lines = append(lines, line.String())
	height := a.geometry().promptRows
	start := max(0, cursorRow-height+1)
	if start >= len(lines) {
		start = 0
	}
	return lines[start:min(len(lines), start+height)]
}
