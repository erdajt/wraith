package ui

import (
	"fmt"
	"reflect"
	"slices"
	"strings"

	"github.com/erdajt/wraith/internal/markdown"
	"github.com/erdajt/wraith/internal/session"
	"github.com/erdajt/wraith/internal/variables"
)

type sheet struct {
	width                       int
	palette                     palette
	identity, directory, toggle string
}

// entry is what the rows of one message depend on besides the sheet, the private values filled in and the names of
// jobs. asked is the call a notice answers, and a message without a turn goes on with the answer above it. whatever
// else changes a row belongs in here, or its row goes stale.
type entry struct {
	message                  session.Message
	asked                    *session.Call
	index, turn, block       int
	selected, open, answered bool
}

type drawing struct {
	rows []rendered
	next int
}

type keptRows struct {
	sheet     sheet
	variables variables.Snapshot
	messages  []keptMessage
}

type keptMessage struct {
	entry
	drawing
	named map[string]string
}

// begin drops all rows when they would be drawn differently now, and those of messages that are gone.
func (k *keptRows) begin(s sheet, v variables.Snapshot, messages int) {
	if k.sheet != s || !k.variables.Equal(v) {
		k.messages = nil
	}
	k.sheet, k.variables = s, v
	kept := min(len(k.messages), messages)
	clear(k.messages[kept:])
	k.messages = append(k.messages[:kept], make([]keptMessage, messages-kept)...)
}

// draw returns the rows of a saved message, drawn anew only when it or a job it names changed. saving a conversation
// copies its messages, so equal contents count as the same.
func (k *keptRows) draw(a *App, e entry, names *jobNames) drawing {
	kept := &k.messages[e.index]
	same := kept.entry == e || reflect.DeepEqual(kept.entry, e)
	for id, name := range kept.named {
		same = same && names.of(id) == name
	}
	if same {
		kept.entry = e
		return kept.drawing
	}

	*kept = keptMessage{entry: e, named: map[string]string{}}
	kept.drawing = a.draw(k.sheet, e, func(id string) string {
		kept.named[id] = names.of(id)
		return kept.named[id]
	}, false)
	return kept.drawing
}

// rows collects what is drawn, each row with where in its message it comes from. a wrapped row hangs under its text:
// Indent is how many leading cells hold no source text, and Cell the source cell of what follows them.
type rows struct {
	sheet
	section            string
	source, cell, hang int
	copied             bool
	drawn              []rendered
}

// at starts a section at its first line.
func (r *rows) at(section string) { r.section, r.source, r.cell = section, 0, 0 }

func (r *rows) add(text string, index int) {
	prefix := 0
	if r.section == "activity-detail" {
		prefix = 4
	}
	for n, row := range markdown.TextRows(text, r.width, r.hang, prefix) {
		line := row.Text
		if r.section == "thinking" {
			line = ink(r.palette.Muted, line)
		}
		indent := 0
		if n > 0 && row.Cell >= r.hang && strings.HasPrefix(line, strings.Repeat(" ", r.hang)) {
			indent = r.hang
		}
		if r.section != "summary" && r.section != "thinking" && r.section != "activity-detail" && !strings.HasPrefix(r.section, "body") && !r.copied {
			row.Copy = nil
		}
		r.drawn = append(r.drawn, rendered{Text: line, Message: index, Block: -1, Section: r.section, Source: r.source, Cell: r.cell + row.Cell, Indent: indent, Copy: row.Copy})
	}
}

// foldable marks the rows from the given one on as those that fold and unfold.
func (r *rows) foldable(from int) {
	for i := from; i < len(r.drawn); i++ {
		r.drawn[i].Thinking = true
	}
}

// draw renders one message. live is the reply being written.
func (a *App) draw(s sheet, e entry, name func(string) string, live bool) drawing {
	if e.message.Notice() {
		return drawing{rows: a.noticeRows(s, e)}
	}
	return a.messageRows(s, e, name, live)
}

// noticeActivity is what the rows of a notice say, with why it was asked for and where it ran.
func noticeActivity(m session.Message, asked *session.Call, directory string) session.Activity {
	activity := m.Activity()
	if activity.Directory != "" && activity.Directory != directory {
		activity.Facts = append(activity.Facts, "directory: "+activity.Directory)
	}
	if why := reason(m, asked); why != "" {
		activity.Facts = append([]string{"reason: " + why}, activity.Facts...)
	}
	return activity
}

// noticeRows are the row of something wraith adds to a conversation and, while it is open, what is folded under it.
func (a *App) noticeRows(s sheet, e entry) []rendered {
	p, activity := s.palette, noticeActivity(e.message, e.asked, s.directory)

	glyph := ink(p.Second, "⎿ ")
	if e.selected {
		glyph = bold(p.Accent, "⎿ ")
	}
	var detail []string
	headline := clean(activity.Headline)
	if e.open {
		detail = append(slices.Clone(activity.Detail), activity.Facts...)
	} else if folded := len(activity.Detail); folded == 1 && !activity.Diff && !activity.Told {
		headline += " · +1 line"
	} else if folded > 1 && !activity.Diff && !activity.Told {
		headline += fmt.Sprintf(" · +%d lines", folded)
	}

	r := rows{sheet: s, section: "activity", hang: 4}
	r.add("  "+glyph+a.expandStyled(ink(p.Muted, headline)), e.index)
	if len(activity.Detail)+len(activity.Facts) > 0 {
		r.foldable(0)
	}
	r.at("activity-detail")
	for n, line := range detail {
		r.source = n
		styled := ink(p.Muted, clean(line))
		if activity.Diff && n < len(activity.Detail) {
			styled = diffLine(p, clean(line))
		}
		r.add("    "+a.expandStyled(styled), e.index)
	}
	return r.drawn
}

// messageRows are the heading, the thinking and the text of what the user or the assistant wrote. a message that
// goes on with the answer above it and has nothing to show gives none.
func (a *App) messageRows(s sheet, e entry, name func(string) string, live bool) drawing {
	p, m, i, block := s.palette, e.message, e.index, e.block
	var drafts *draftStream
	if live {
		drafts = a.liveDrafts(i)
	}
	var content string
	if drafts != nil {
		content = mentioned(drafts.text, name)
	} else {
		content = displayed(m, e.answered, name)
	}
	if strings.TrimSpace(m.Thinking) == "" {
		m.Thinking = ""
	}
	if e.turn == 0 && content == "" && m.Thinking == "" && drafts == nil {
		return drawing{next: block}
	}

	r := rows{sheet: s, section: "header"}
	if e.turn > 0 {
		heading := messageHeading(s.identity, m, e.turn, e.selected, s.width, bold(p.Second, workingText[0]), p)
		r.drawn = append(r.drawn, rendered{Text: heading, Message: i, Turn: e.turn, Block: -1, Section: r.section})
	}

	thinks := live && a.thinks()
	if m.Thinking == "" && m.Thought > 0 && !thinks {
		r.section = "thinking-header"
		start := len(r.drawn)
		r.add(ink(p.Muted, "◦ thought for "+spent(m.Thought)), i)
		r.foldable(start)
	}
	if m.Thinking != "" {
		arrow := "▸"
		if e.open {
			arrow = "▾"
		}
		r.section = "thinking-header"
		start := len(r.drawn)
		said := arrow + " thought · "
		if m.Thought > 1 && !thinks {
			said = arrow + " thought for " + spent(m.Thought) + " · "
		}
		if !p.Tips {
			said = strings.TrimSuffix(said, " · ")
		}
		r.add(ink(p.Muted, said)+keyHints(s.toggle+" or click to toggle", p), i)
		r.foldable(start)

		if e.open {
			r.section = "thinking"
			for n, line := range strings.Split(a.expandStyled(clean(m.Thinking)), "\n") {
				r.source = n
				r.add(ink(p.Muted, line), i)
			}
		}
	}

	var lines []markdown.Row
	if content != "" {
		if m.Role == "assistant" {
			lines, block = markdown.Render(clean(content), s.width, p, block, a.expandStyled)
		} else {
			lines, _ = markdown.Render(clean(content), s.width, p, -1, a.expandStyled)
		}
	}
	for _, line := range lines {
		r.section, r.source, r.cell = "body", line.Source, line.Cell
		if line.Region != "" {
			r.section += ":" + line.Region
		}
		start := len(r.drawn)
		r.add(line.Text, i)
		frames := make([]markdown.CopySpan, len(r.drawn)-start)
		for j := range frames {
			frames[j] = r.drawn[start+j].Copy[0]
		}
		copies := markdown.RemapCopy(line.Copy, frames)
		for j := start; j < len(r.drawn); j++ {
			row := &r.drawn[j]
			row.Block, row.Spans, row.Copy, row.Part, row.Indent = line.Block, line.Spans, copies[j-start], line.Part, line.Indent
		}
	}
	if drafts != nil {
		for _, source := range drafts.sources {
			r.drawn = append(r.drawn, a.draftRows(drafts, source, i, s.width)...)
		}
	}

	meta := ""
	if m.Edited {
		meta += " · edited"
	}
	if m.Interrupted {
		meta += " · interrupted"
	}
	if e.turn == 0 && meta != "" && len(r.drawn) > 0 {
		r.at("meta")
		r.add(ink(p.Muted, strings.TrimPrefix(meta, " · ")), i)
	}
	return drawing{rows: r.drawn, next: block}
}
