package ui

import (
	"encoding/json"
	"slices"
	"strconv"
	"strings"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/erdajt/wraith/internal/session"
)

// pinKey opens a pin in the editor or persists its removal before refreshing the picker.
func (a *App) pinKey(k tea.KeyMsg) (tea.Cmd, bool) {
	key := k.String()
	edit, remove := key == a.Config.Keys["pin_edit"], key == a.Config.Keys["pin_remove"]
	if !edit && !remove {
		return nil, false
	}

	m := a.popup
	if m.Index < 0 || m.Index >= len(m.Items) {
		return nil, true
	}
	index, err := strconv.Atoi(m.Items[m.Index].Value)
	if err != nil || index < 0 || index >= len(a.Session.Pins) {
		return nil, true
	}
	if edit {
		a.popup = nil
		return a.edit("pin", "", index), true
	}

	if a.demo {
		a.notice = "demo pins are read-only"
		return nil, true
	}

	candidate := a.Session.Clone()
	candidate.Pins = append(candidate.Pins[:index], candidate.Pins[index+1:]...)
	if err := a.Store.Save(candidate); err != nil {
		a.notice = err.Error()
		return nil, true
	}
	a.Session = candidate
	a.memoryCommand("pins", "")
	a.popup.Index = min(m.Index, max(0, len(a.popup.Items)-1))
	return nil, true
}

// selectionPin gathers the text of a pin from a selection. private values are filled in on screen, where a row or the
// selection may end within one, so a line that holds one is taken whole and as it was written, with its reference.
type selectionPin struct {
	app     *App
	texts   map[mouseSource]writtenText
	taken   map[mouseSource]bool
	refused bool
}

// writtenText is a text in lines, as it was written and with its private values redacted.
type writtenText struct{ lines, redacted []string }

func (a *App) newSelectionPin() *selectionPin {
	return &selectionPin{app: a, texts: map[mouseSource]writtenText{}, taken: map[mouseSource]bool{}}
}

// pinSelection pins what is selected where the focus is, as /pin does.
func (a *App) pinSelection() tea.Cmd {
	pin, text := a.newSelectionPin(), ""
	if a.mouseSelection != nil {
		if s := a.takeMouseSelection(); s != nil {
			text, _ = s.snapshot.selectLines(s.from, s.to, pin.line)
		}
	} else if selected := a.Prompt.Selections(); a.focus == "prompt" && len(selected) > 0 {
		text = pin.draft(selected)
		a.Prompt.Mode, a.Prompt.Pos = "normal", selected[0][0]
	} else if a.focus == "chat" && a.visualMode != "" {
		text = a.selectedText(pin)
		if a.visualMode == "" {
			return nil
		}
		a.visualMode = ""
	}

	if pin.refused {
		a.notice = "nothing pinned: a private value cannot be told apart in this text · write the pin with /pin"
		return nil
	}
	if strings.TrimSpace(text) == "" {
		a.notice = "nothing selected"
		return nil
	}
	return a.runNativeCommand("pin", a.Variables.Redact(text))
}

// draft gathers the selected parts of the prompt.
func (p *selectionPin) draft(ranges [][2]int) string {
	text := p.app.Prompt.Text
	var out []string
	for _, r := range ranges {
		first := strings.Count(string(text[:r[0]]), "\n")
		selected := strings.TrimSuffix(string(text[r[0]:min(r[1], len(text))]), "\n")
		for i, part := range strings.Split(selected, "\n") {
			if line, taken := p.line(mouseSource{section: "prompt", line: first + i}, part); taken {
				out = append(out, line)
			}
		}
	}
	return strings.Join(out, "\n")
}

// line returns what is pinned for the selected part of a line, and whether that is not pinned yet.
func (p *selectionPin) line(source mouseSource, selected string) (string, bool) {
	switch source.section {
	case "header", "meta", "gap", "summary-header", "summary-gap", "thinking-header", "draft-header":
		return selected, true
	}
	if selected == "" {
		return "", true
	}

	at := source.line
	source.line, source.part = 0, 0
	source.section, _, _ = strings.Cut(source.section, ":")
	text, known := p.texts[source]
	if !known {
		text = p.app.writtenText(source)
		p.texts[source] = text
	}
	if at < 0 || at >= len(text.lines) {
		p.refused = true
		return "", false
	}

	private := p.app.privateLine(text, at)
	if source.section == "body" {
		// a narrow table repeats its head in the rows
		for above := at - 1; !private && above >= 0 && strings.Contains(text.lines[above], "|"); above-- {
			private = p.app.privateLine(text, above)
		}
	}
	if !private {
		return selected, true
	}
	source.line = at
	if p.taken[source] {
		return "", false
	}
	p.taken[source] = true
	return clean(text.redacted[at]), true
}

func (a *App) privateLine(text writtenText, at int) bool {
	_, filled := a.Variables.Expand(text.lines[at])
	return len(filled) > 0 || text.redacted[at] != text.lines[at]
}

// writtenText returns the text rows were drawn from, and none when its lines are not those on screen, as with a
// private value that runs over lines.
func (a *App) writtenText(source mouseSource) writtenText {
	messages := a.Session.Messages
	if source.message == len(messages) && a.busy {
		messages = append(slices.Clip(messages), a.partial)
	}
	var lines []string
	switch source.section {
	case "prompt":
		lines = strings.Split(a.Prompt.String(), "\n")
	case "summary":
		lines = strings.Split(a.Session.Summary, "\n")
	case "queued":
		for _, text := range a.queued {
			lines = append(append(append(lines, ""), strings.Split(text, "\n")...), "")
		}
	case "deferred":
		for _, change := range a.deferred {
			lines = append(lines, change.said)
		}
	case "waiting":
		if a.held != nil {
			lines = []string{a.held.row}
		}
	case "draft-body":
		if draft := a.liveDrafts(source.message).source(source.draft); draft != nil {
			lines = strings.Split(draft.projection.body, "\n")
		}
	case "body":
		lines = strings.Split(a.messageAt(source.message), "\n")
	case "thinking", "activity", "activity-detail":
		if source.message < 0 || source.message >= len(messages) {
			break
		}
		m := messages[source.message]
		if source.section == "thinking" {
			lines = strings.Split(m.Thinking, "\n")
			break
		}
		var asked *session.Call
		if source.message > 0 && messages[source.message-1].Role == "assistant" {
			asked = messages[source.message-1].Call
		}
		activity := noticeActivity(m, asked, a.Variables.Redact(a.runDirectory()))
		if source.section == "activity-detail" {
			lines = append(slices.Clone(activity.Detail), activity.Facts...)
		} else if whole, err := json.Marshal(m); err == nil && !a.Variables.Contains(string(whole)) {
			// a headline is shortened, maybe within a value
			lines = []string{activity.Headline}
		}
	}

	text := strings.Join(lines, "\n")
	redacted := strings.Split(a.Variables.Redact(text), "\n")
	if len(redacted) != len(lines) || strings.Count(clean(text), "\n") != len(lines)-1 {
		return writtenText{}
	}
	return writtenText{lines, redacted}
}
