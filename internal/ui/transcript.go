package ui

import (
	"slices"
	"strings"

	"github.com/erdajt/wraith/internal/markdown"
)

type rendered struct {
	Draft        draftRef
	Part         int
	Spans        []markdown.Span
	Copy         []markdown.CopySpan
	Block        int
	Thinking     bool
	Text         string
	Message      int
	Turn         int
	Section      string
	Source, Cell int
	Indent       int
}

// transcript renders conversation rows with message, thinking and code-block metadata.
func (a *App) transcript(w int) []rendered {
	return a.windowTranscript(a.conversationView, w, a.focus == "chat")
}

// windowTranscript renders one view without borrowing another window's navigation state. every queued row has its own
// source line, so a cursor resting on one stays there. the rows of a message are kept until something in them changes.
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

	s := sheet{width: w, palette: p, identity: a.responseIdentity(), directory: a.Variables.Redact(a.runDirectory()), toggle: a.Config.Keys["thinking_toggle"]}
	out := rows{sheet: s, section: "summary-header", drawn: make([]rendered, 0, len(view.rows)+8)}
	if a.Session.Summary != "" {
		out.add(ink(p.Second, "◌ compacted memory")+tip(ink(p.Second, " · "), "/archives restores originals", p), -1)
		out.section = "summary"
		for i, line := range strings.Split(a.expandStyled(ink(p.Muted, clean(a.Session.Summary))), "\n") {
			out.source = i
			out.add(line, -1)
		}
		out.at("summary-gap")
		out.add("", -1)
	}

	messages := slices.Clip(a.Session.Messages)
	if a.busy && !a.compacting && a.partial.Role != "" {
		messages = append(messages, a.partial)
	}

	if view.kept == nil {
		view.kept = &keptRows{}
	}
	view.kept.begin(s, a.Variables, len(a.Session.Messages))
	names := jobNames{messages: messages}
	block, turns, last := 0, 0, -1
	for i, m := range messages {
		if m.Notice() && superseded(messages, i) {
			continue
		}

		e := entry{message: m, index: i, selected: focused && view.selected == i}
		if m.Notice() {
			e.open = a.activityOpen(i)
			if i > 0 && messages[i-1].Role == "assistant" {
				e.asked = messages[i-1].Call
			}
		} else {
			e.open = m.Thinking != "" && a.thinkingOpen(i)
			e.answered = answered(messages, i)
			if !continues(messages, i) {
				turns++
				e.turn = turns
			}
			if m.Role == "assistant" {
				e.block = block
			}
		}

		var drawn drawing
		if i < len(a.Session.Messages) {
			drawn = view.kept.draw(a, e, &names)
		} else {
			drawn = a.draw(s, e, names.of, true)
		}
		if m.Role == "assistant" {
			block = drawn.next
		}
		if len(drawn.rows) == 0 {
			continue
		}
		if last >= 0 && !m.Notice() {
			out.at("gap")
			out.add("", last)
		}
		out.drawn = append(out.drawn, drawn.rows...)
		last = i
	}
	if last >= 0 {
		out.at("gap")
		out.add("", last)
	}

	out.at("queued")
	for _, text := range a.queued {
		out.add(ink(p.Muted, "◇ YOU  queued · sent with the next model call"), -1)
		out.source++
		out.copied = true
		for _, line := range strings.Split(clean(text), "\n") {
			out.add(ink(p.Muted, line), -1)
			out.source++
		}
		out.copied = false
		out.add("", -1)
		out.source++
	}
	out.at("deferred")
	for _, change := range a.deferred {
		out.add(ink(p.Muted, "◇ after this response · "+clean(change.said)), -1)
		out.source++
	}
	if a.quiet() {
		out.at("waiting")
		out.hang = 4
		hint := " · waits for you · enter decides"
		if does := a.held.entered(); does != "" {
			hint = " · waits for you · enter " + does + " · click or /pending decides"
		}
		out.add("  "+bold(p.Warn, "⎿ ")+ink(p.FG, clean(a.held.row))+ink(p.Muted, hint), -1)
	}
	view.reflow(out.drawn)
	return out.drawn
}
