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
	Part         int
	Spans        []markdown.Span
	Block        int
	Thinking     bool
	Text         string
	Message      int
	Section      string
	Source, Cell int
}

// transcript renders conversation rows with message, thinking and code-block metadata.
func (a *App) transcript(w int) []rendered {
	return a.windowTranscript(a.conversationView, w, a.focus == "chat")
}

// windowTranscript renders one view without borrowing another window's navigation state.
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
	section, sourceLine, sourceCell := "summary-header", 0, 0
	add := func(text string, index int) {
		// rows break between words; a body row arrives already wrapped and passes through as it is.
		rows, cells := markdown.Lines(text, w)
		for n, line := range rows {
			if section == "thinking" {
				line = ink(p.Muted, line)
			}
			out = append(out, rendered{Text: line, Message: index, Block: -1, Section: section, Source: sourceLine, Cell: sourceCell + cells[n]})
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
		// only a reply being written is drawn: the check of a request is model work too, and has no message.
		messages = append(messages, a.partial)
	}

	// rows sit directly under the text that led to them, and a blank line opens whatever text comes next.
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
			if why := reason(messages, i); why != "" {
				activity.Facts = append([]string{"reason: " + why}, activity.Facts...)
			}
			glyph := ink(p.Second, "⎿ ")
			if focused && view.selected == i {
				glyph = bold(p.Accent, "⎿ ")
			}
			section, sourceLine, sourceCell = "activity", 0, 0
			start := len(out)
			// a row stays one line until it is opened: output and pages are read on demand, like thinking.
			var detail []string
			headline := clean(activity.Headline)
			if a.activityOpen(i) {
				detail = append(slices.Clone(activity.Detail), activity.Facts...)
			} else if folded := len(activity.Detail); folded == 1 {
				headline += " · +1 line"
			} else if folded > 1 {
				headline += fmt.Sprintf(" · +%d lines", folded)
			}
			add("  "+glyph+a.expandStyled(ink(p.Muted, headline)), i)
			for j := start; j < len(out); j++ {
				out[j].Thinking = len(activity.Detail)+len(activity.Facts) > 0
			}
			section = "activity-detail"
			for n, line := range detail {
				sourceLine = n
				add("    "+a.expandStyled(ink(p.Muted, clean(line))), i)
			}
			before, last = "row", i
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
		content := display(messages, i)
		if continued && content == "" && m.Thinking == "" {
			// a step that only made a request: the row under it says what was asked and what came of it.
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

		// a reply still being written thinks for as long as it has not said anything yet.
		thinks := i == len(a.Session.Messages) && a.phase == "thinking" && !a.thinkingSince.IsZero()
		if m.Thinking == "" && (m.Thought > 0 || thinks) {
			// the provider says the model thought and keeps the text: the row says so, and has nothing to unfold.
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
			said := arrow + " thinking · "
			if thinks {
				said += spent(time.Since(a.thinkingSince).Milliseconds()) + " · "
			} else if m.Thought > 1 {
				said = arrow + " thought for " + spent(m.Thought) + " · "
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

		// only thinking is drawn muted. what the assistant writes keeps its colour whatever follows it: text
		// that turned gray once a tool call or another sentence came after it read as if it had become thinking.
		var lines []markdown.Row
		if content != "" {
			if m.Role == "assistant" {
				lines, block = markdown.Render(clean(content), w, p, block, a.expandStyled)
			} else {
				// /blocks offers what the assistant suggested, so a fence the user wrote is not numbered.
				lines, _ = markdown.Render(clean(content), w, p, -1, a.expandStyled)
			}
		}
		for _, line := range lines {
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
	// queued prompts are shown below the live reply; they are not messages yet, so nothing can select or edit them.
	// every row gets its own source line, so a cursor resting on one stays there when the view is rebuilt.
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
	// what the user asked for while the assistant answers and that waits for the answer is listed with it.
	section, sourceLine, sourceCell = "deferred", 0, 0
	for _, change := range a.deferred {
		add(ink(p.Muted, "◇ after this response · "+clean(change.said)), -1)
		sourceLine++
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
	start := max(0, cursorRow-3)
	if start >= len(lines) {
		start = 0
	}
	return lines[start:min(len(lines), start+4)]
}
