package ui

import (
	"fmt"
	"strings"

	"github.com/erdajt/wraith/internal/contextual"
	"github.com/erdajt/wraith/internal/session"
)

// continues reports whether an assistant message belongs to the answer above it: everything the assistant
// writes between two of the user's messages reads as one answer under one header.
func continues(messages []session.Message, i int) bool {
	if messages[i].Role != "assistant" {
		return false
	}
	j := i - 1
	for j >= 0 && messages[j].Notice() {
		j--
	}
	return j >= 0 && messages[j].Role == "assistant"
}

// answered reports whether the request an assistant message makes has its answer below it: a receipt, a result,
// a page, or a notice saying it did not run. the completion of some other job is not an answer.
func answered(messages []session.Message, i int) bool {
	if messages[i].Role != "assistant" {
		return false
	}
	for j := i + 1; j < len(messages) && messages[j].Notice(); j++ {
		if e := messages[j].Evidence; e == nil || e.Kind != "finished" {
			return true
		}
	}
	return false
}

// display returns a message as the conversation shows it. a request that was answered is left out:
// the row under it names the command or tool with what came of it. what else the text holds stays.
// job names are written in before a request fence becomes the label that stands for it.
func display(messages []session.Message, i int) string {
	names := jobNames{messages: messages}
	return displayed(messages[i], answered(messages, i), names.of)
}

// displayed is display for a message whose answer and job names are known.
func displayed(m session.Message, answered bool, name func(string) string) string {
	show := contextual.DisplayContent
	if answered {
		if m.Call == nil {
			show = contextual.DisplayAnswered
		}
		m.Call = nil
	}
	written := contextual.Put(m)
	if m.Role == "assistant" {
		written = mentioned(written, name)
	}
	content := show(written)
	return strings.Trim(strings.TrimRight(content, " \t\n"), "\n")
}

// plain escapes the characters markdown would read as formatting.
func plain(text string) string {
	var out strings.Builder
	for _, char := range text {
		if strings.ContainsRune("\\`*_{}[]()#+-.!>|~", char) {
			out.WriteByte('\\')
		}
		out.WriteRune(char)
	}
	return out.String()
}

// reason returns why the assistant asked for the command a notice of an older build answers. the row of a tool brings
// its own.
func reason(m session.Message, asked *session.Call) string {
	if m.Evidence == nil || m.Evidence.Tool != "" || asked == nil || asked.Name != contextual.CommandTool {
		return ""
	}
	request, err := contextual.Command(*asked)
	if err != nil {
		return ""
	}
	return strings.Join(strings.Fields(request.Reason), " ")
}

// superseded reports whether a later row says how the job of this one went on, so that it stands for both. the files a
// job wrote have rows of their own.
func superseded(messages []session.Message, i int) bool {
	e := messages[i].Evidence
	if e == nil || !e.Provisional() {
		return false
	}
	for _, later := range messages[i+1:] {
		if l := later.Evidence; l != nil && l.ID == e.ID && l.Conclusive() {
			return true
		}
	}
	return false
}

// turn numbers the header a message is drawn under, counting headers from the first.
func turn(messages []session.Message, i int) int {
	n := 0
	for j := 0; j <= i && j < len(messages); j++ {
		if !messages[j].Notice() && !continues(messages, j) {
			n++
		}
	}
	return n
}

// activityOpen reports whether a notice's folded detail is shown.
func (a *App) activityOpen(index int) bool {
	return a.thinkingExpanded["row:"+a.thinkingKey(index)]
}

// stepMessage selects the nearest message in a direction that has something on screen.
func (a *App) stepMessage(direction int) {
	shown := map[int]bool{}
	for _, line := range a.transcript(a.chatWidth()) {
		shown[line.Message] = true
	}
	for next := a.selected + direction; next >= 0 && next < len(a.Session.Messages); next += direction {
		if shown[next] {
			a.selected = next
			break
		}
	}
	a.jumpSelected()
}

// spent says how long something took the way a person would, from milliseconds.
func spent(milliseconds int64) string {
	seconds := max(1, (milliseconds+500)/1000)
	if seconds < 60 {
		return fmt.Sprintf("%ds", seconds)
	}
	return fmt.Sprintf("%dm %02ds", seconds/60, seconds%60)
}
