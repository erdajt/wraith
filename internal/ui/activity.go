package ui

import (
	"regexp"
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

// concludes reports whether an assistant message is the last word of its answer so far. what comes before it
// is narration on the way there, and reads quieter.
func concludes(messages []session.Message, i int) bool {
	for j := i + 1; j < len(messages); j++ {
		if !messages[j].Notice() {
			return messages[j].Role != "assistant"
		}
	}
	return true
}

// makesRequest reports whether an assistant message requests a command or a tool.
func makesRequest(m session.Message) bool {
	if m.Role != "assistant" {
		return false
	}
	tool, _ := contextual.RequestedTool(m.Content)
	command, _ := contextual.RequestedCommand(m.Content)
	return tool != nil || command != nil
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
// the row under it names the command or tool with what came of it.
func display(messages []session.Message, i int) string {
	written := messages[i].Content
	if messages[i].Role == "assistant" {
		// names go into the assistant's own words, before a request fence becomes the label that stands for it.
		written = mentioned(messages, written)
	}
	content := contextual.DisplayContent(written)
	if answered(messages, i) {
		content = contextual.DisplayAnswered(written)
	}
	return strings.Trim(strings.TrimRight(content, " \t\n"), "\n")
}

// mention finds what could be the id of a job, alone or as the whole of a code span.
var mention = regexp.MustCompile("`?\\b[0-9a-f]{8}(?:[0-9a-f]{16})?\\b`?")

// mentioned writes, where the assistant's words first give the id of a job of this conversation, what that
// job is called, so the user reads a name beside the eight characters. ids in code are left as they are.
func mentioned(messages []session.Message, content string) string {
	if !mention.MatchString(content) {
		return content
	}
	names := map[string]string{}
	for _, m := range messages {
		if e := m.Evidence; e != nil && len(e.ID) >= 8 && names[e.ID[:8]] == "" {
			names[e.ID[:8]] = session.Brief(e.Title, e.Tool, e.Command)
		}
	}
	seen, fenced := map[string]bool{}, false
	lines := strings.Split(content, "\n")
	for n, line := range lines {
		if strings.HasPrefix(strings.TrimSpace(line), "```") {
			fenced = !fenced
			continue
		}
		if fenced {
			continue
		}
		var out strings.Builder
		last := 0
		for _, at := range mention.FindAllStringIndex(line, -1) {
			found := line[at[0]:at[1]]
			id := strings.Trim(found, "`")
			spanned := strings.HasPrefix(found, "`") && strings.HasSuffix(found, "`")
			// an id that only touches a backtick, or stands after an odd number of them, is part of a longer code span.
			inside := !spanned && (len(found) != len(id) || strings.Count(line[:at[0]], "`")%2 == 1)
			name := names[id[:8]]
			if name == "" || inside || seen[id[:8]] {
				continue
			}
			seen[id[:8]] = true
			if cut := []rune(name); len(cut) > 48 {
				name = string(cut[:47]) + "…"
			}
			out.WriteString(line[last:at[0]])
			out.WriteString("**" + plain(name) + "** `" + id[:8] + "`")
			last = at[1]
		}
		out.WriteString(line[last:])
		lines[n] = out.String()
	}
	return strings.Join(lines, "\n")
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

// reason returns why the assistant asked for the command a notice answers, for the notice directly under the request.
func reason(messages []session.Message, i int) string {
	if i == 0 || messages[i].Evidence == nil || messages[i].Evidence.Tool != "" || messages[i-1].Role != "assistant" {
		return ""
	}
	if request, _ := contextual.RequestedCommand(messages[i-1].Content); request != nil {
		return strings.Join(strings.Fields(request.Reason), " ")
	}
	return ""
}

// superseded reports whether a receipt's job has since ended in this conversation, so the row of its result
// stands for both.
func superseded(messages []session.Message, i int) bool {
	e := messages[i].Evidence
	if e == nil || e.Kind != "started" && e.Kind != "waiting" {
		return false
	}
	for _, later := range messages[i+1:] {
		if l := later.Evidence; l != nil && l.ID == e.ID && (l.Kind == "result" || l.Kind == "finished") {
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
