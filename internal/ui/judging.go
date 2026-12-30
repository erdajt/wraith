package ui

import (
	"slices"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/erdajt/wraith/internal/judge"
	"github.com/erdajt/wraith/internal/plugin"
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
	words, skipped := judge.Excerpt(said)
	return map[string]any{"words": slices.Concat([]string{}, words), "skipped": skipped}, nil
}

// userWords returns what the user typed in this conversation, oldest first, with private values redacted.
// an agent's conversation was opened by its parent's assistant, so the words are those of the conversation it descends from.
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
