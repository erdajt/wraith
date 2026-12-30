package ui

import (
	"cmp"
	"context"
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

// queryFailure is why a package gets no answer, under a code of its own and with private values taken out of the text.
type queryFailure struct{ code, text string }

func (f queryFailure) Error() string { return f.text }

// unhurried reports whether a query waits for the user, a shell, a conversation or files, as long as it takes, and does
// not count as a read.
func unhurried(query plugin.WorkspaceQuery) bool {
	return query.Kind == editKind || query.Kind == pasteKind || query.Kind == tellKind || query.Kind == restoreKind || query.Options.Own
}

// queryContext bounds a query: a read ends soon, a model may take as long as the package gives it.
func queryContext(query plugin.WorkspaceQuery) (context.Context, context.CancelFunc) {
	limit := 10 * time.Second
	if query.Kind == askKind {
		limit = cmp.Or(time.Duration(query.Options.TimeoutMS)*time.Millisecond, askTime)
	}
	if unhurried(query) {
		return context.WithCancel(context.Background())
	}
	return context.WithTimeout(context.Background(), limit)
}

// queryRoom reports whether one more query can start. asks are counted apart from the reads, which would otherwise
// wait behind slow models; every conversation can have one and a few are left.
func (a *App) queryRoom(query plugin.WorkspaceQuery) bool {
	asks, reads := 0, 0
	for _, state := range a.pluginQueries {
		if state.query.Kind == askKind {
			asks++
		} else if !unhurried(state.query) {
			reads++
		}
	}
	if query.Kind == askKind {
		return asks < maxAsks
	}
	return unhurried(query) || reads < maxQueries
}

// askModel puts a package's question to the model of the conversation whose call it is made in, or of the one on
// screen. it is a request of its own: no tools, nothing saved, nothing repeated, and the conversation goes on as it
// was.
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
				err = queryFailure{"held", private.Redact(err.Error())}
			case err != nil:
				err = queryFailure{"provider", private.Redact(err.Error())}
			}
			answer := map[string]any{"text": private.Redact(response.Message.Content), "cut": response.Reason == "length"}
			return workspaceQueryMsg{state: state, data: workspaceQueryResult(state.query, answer, err)}
		}
	})
}
