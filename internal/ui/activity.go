package ui

import (
	"github.com/erdajt/wraith/internal/contextual"
	"github.com/erdajt/wraith/internal/session"
)

// continues reports whether an assistant message carries on the answer above it:
// the notices before it answer a request that answer made, so the two read as one reply.
func continues(messages []session.Message, i int) bool {
	j := i - 1
	for j >= 0 && messages[j].Notice() {
		j--
	}
	return j < i-1 && j >= 0 && messages[i].Role == "assistant" && makesRequest(messages[j])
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

// answered returns the task tool label to leave out of a message once the next message is that job's notice,
// whose row says the same with the result.
func answered(messages []session.Message, i int) string {
	if i+1 >= len(messages) || messages[i+1].Evidence == nil || messages[i].Role != "assistant" {
		return ""
	}
	tool, err := contextual.RequestedTool(messages[i].Content)
	if err != nil || tool == nil || tool.Tool == "extension" || tool.ID != messages[i+1].Evidence.ID {
		return ""
	}
	return "[" + tool.Tool + " · command " + tool.ID + "]\n"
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
