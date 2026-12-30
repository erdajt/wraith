package ui

import (
	"strings"
	"unicode/utf8"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/erdajt/wraith/internal/plugin"
)

// what a conversation says of the words of its user, in bytes: the goal, any other message and all of them.
const (
	goalBytes    = 4000
	messageBytes = 2000
	totalBytes   = 8000
)

// wordsFor is what the user asked for in the conversation whose call a package decides on: the goal and what they said
// last. a package may show it to the model, so it holds references and nothing the user did not type.
func (a *App) wordsFor(query plugin.WorkspaceQuery) (map[string]any, error) {
	asked := a.askedIn(query.Invocation)
	if asked == nil {
		return nil, queryFailure{"refused", "the user's words are for a decision on a call"}
	}
	var said []string
	a.within(asked, func() tea.Cmd {
		said = a.userWords()
		return nil
	})
	words, skipped := excerpt(said)
	return map[string]any{"words": append([]string{}, words...), "skipped": skipped}, nil
}

// userWords returns what the user typed in this conversation, oldest first, with private values redacted. an agent's
// conversation was opened by its parent's assistant, so the words are those of the conversation it descends from.
func (a *App) userWords() []string {
	s := a.Session
	if s.Parent != "" {
		if parent := a.conversationOf(s.Parent); parent != nil {
			s = parent.Session
		} else if saved, err := a.Store.Load(s.Parent); err == nil {
			s = saved
		} else {
			return nil
		}
	}
	words := []string{}
	for _, m := range s.Messages {
		if m.Role == "user" && !m.Notice() {
			words = append(words, a.Variables.Redact(m.Content))
		}
	}
	return words
}

// excerpt keeps the first message, which states the goal, and the most recent ones that fit beside it.
// skipped counts the messages left out between them.
func excerpt(messages []string) (shown []string, skipped int) {
	if len(messages) == 0 {
		return nil, 0
	}
	shown = []string{cut(messages[0], goalBytes)}
	used, first := len(shown[0]), len(messages)
	for index := len(messages) - 1; index > 0; index-- {
		text := cut(messages[index], messageBytes)
		if used+len(text) > totalBytes {
			break
		}
		used, first = used+len(text), index
	}
	for index := first; index < len(messages); index++ {
		shown = append(shown, cut(messages[index], messageBytes))
	}
	return shown, first - 1
}

// cut shortens text to limit bytes on a character boundary and says that it did.
func cut(text string, limit int) string {
	text = strings.TrimSpace(text)
	if len(text) <= limit {
		return text
	}
	for limit > 0 && !utf8.RuneStart(text[limit]) {
		limit--
	}
	return text[:limit] + " [cut here]"
}
