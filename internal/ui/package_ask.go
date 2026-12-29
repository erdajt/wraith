package ui

import (
	"cmp"
	"errors"
	"time"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/erdajt/wraith/internal/ollama"
	"github.com/erdajt/wraith/internal/plugin"
	"github.com/erdajt/wraith/internal/provider"
	"github.com/erdajt/wraith/internal/session"
)

const (
	askKind      = "model.ask"
	askTime      = 30 * time.Second
	maxAsks      = 12
	maxQueries   = 16
	thinkingRoom = 1024
)

// askFailure is why the model gave a package no answer, with private values taken out of the text.
type askFailure struct{ code, text string }

func (f askFailure) Error() string { return f.text }

// queryTime bounds a query: a read ends soon, a model may take as long as the package gives it.
func queryTime(query plugin.WorkspaceQuery) time.Duration {
	if query.Kind != askKind {
		return 10 * time.Second
	}
	return cmp.Or(time.Duration(query.Options.TimeoutMS)*time.Millisecond, askTime)
}

// queryRoom reports whether one more query can start. asks are counted apart from the reads, which would otherwise
// wait behind slow models; every conversation can have one and a few are left.
func (a *App) queryRoom(query plugin.WorkspaceQuery) bool {
	asks := 0
	for _, state := range a.pluginQueries {
		if state.query.Kind == askKind {
			asks++
		}
	}
	if query.Kind == askKind {
		return asks < maxAsks
	}
	return len(a.pluginQueries)-asks < maxQueries
}

// askModel puts a package's question to the model of the conversation whose call it is made in, or of the one on screen.
// it is a request of its own: no tools, nothing saved, nothing repeated, and the conversation goes on as it was.
func (a *App) askModel(state *workspaceQueryState) tea.Cmd {
	c := cmp.Or(a.askedIn(state.query.Invocation), a.shown)
	return a.within(c, func() tea.Cmd {
		options, room := state.query.Options, 0
		think, err := a.Info.Think("off")
		if err != nil {
			think, _ = a.Info.Think("low")
			room = thinkingRoom
		}
		request := ollama.Request{
			Model: a.Session.Model, Think: think, KeepAlive: a.Config.KeepAlive,
			Options: ollama.Options{Context: a.contextLimit(), Predict: options.MaxTokens + room, Threads: a.Config.Threads},
		}
		if options.Format != "" {
			request.Format = options.Format
		}
		for _, m := range options.Messages {
			request.Messages = append(request.Messages, session.Message{Role: m.Role, Content: m.Content})
		}

		client, private := a.Client, a.Variables
		return func() tea.Msg {
			response, err := client.Chat(state.context, request, nil)
			switch {
			case state.context.Err() != nil:
				err = state.context.Err()
			case errors.Is(err, provider.ErrWithheld):
				err = askFailure{"held", private.Redact(err.Error())}
			case err != nil:
				err = askFailure{"provider", private.Redact(err.Error())}
			}
			answer := map[string]any{"text": private.Redact(response.Message.Content), "cut": response.Reason == "length"}
			return workspaceQueryMsg{state: state, data: workspaceQueryResult(state.query, answer, err)}
		}
	})
}
