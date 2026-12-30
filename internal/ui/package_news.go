package ui

import (
	"fmt"
	"slices"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/erdajt/wraith/internal/plugin"
	"github.com/erdajt/wraith/internal/runner"
	"github.com/erdajt/wraith/internal/session"
)

// tellKind gives a conversation a message of a package, once.
const tellKind = "conversations.tell"

// maxNews bounds what may wait to be told to one conversation.
const maxNews = 32

// packageNews is what a package has for a conversation until that is saved with it. it is kept by the id of the
// session, because the conversation it belongs to can be replaced and opened again meanwhile.
type packageNews struct {
	state *workspaceQueryState
	id    string
	run   *runner.Record
	told  bool
}

// startTelling keeps a message for an open conversation. one that is told how a job ended settles it.
func (a *App) startTelling(state *workspaceQueryState) tea.Cmd {
	options, name := state.query.Options, plugin.PackageOf(state.query.Owner)
	answer := func(result any, err error) tea.Cmd {
		return a.deliverWorkspaceQuery(workspaceQueryMsg{state: state, data: workspaceQueryResult(state.query, result, err)})
	}
	if options.Asked && state.query.Invocation != "" {
		return answer(nil, queryFailure{"refused", "inside a call nothing is what the user asked for"})
	}
	c := a.conversationOf(options.Session)
	if c == nil || c.ended {
		return answer(nil, queryFailure{"resting", "that conversation is not open"})
	}

	news := &packageNews{state: state, id: name + ":" + options.Key}
	if options.Job != "" {
		news.id = options.Job
	}
	if slices.Contains(c.Session.DeliveredRuns, news.id) {
		return answer(map[string]string{"status": "known"}, nil)
	}
	if options.Job != "" {
		run, err := a.endedJob(name, options.Job)
		if err == nil && run.Session != options.Session {
			err = missing("that job belongs to another conversation")
		}
		if err != nil {
			return answer(nil, err)
		}
		news.run = &run
	}

	waiting := 0
	for _, n := range a.tellings {
		if n.state.query.Options.Session == options.Session {
			waiting++
		}
	}
	if waiting >= maxNews {
		return answer(nil, queryFailure{"limit", fmt.Sprintf("%d messages of packages already wait for that conversation", waiting)})
	}
	a.tellings = append(a.tellings, news)
	return nil
}

// packageResults are the messages of packages for this conversation, in the order they came.
func (a *App) packageResults() []delivery {
	var results []delivery
	for _, n := range a.tellings {
		if n.told || n.state.query.Options.Session != a.Session.ID {
			continue
		}
		results = append(results, delivery{
			id: n.id, ready: n.run == nil || a.recoveredRunReady(n.id), asked: n.state.query.Options.Asked,
			tell: func(s *session.Session) (bool, bool) {
				a.tellNews(s, n)
				return n.state.query.Options.Wake, n.state.query.Options.Wake
			},
			forget: func() {
				n.told = true
				if n.run != nil {
					a.settledRuns[n.id] = true
				}
			},
		})
	}
	return results
}

// tellNews adds a message of a package to its conversation, as long as what a command gets. how a job ended answers the
// call that started it, with the files it wrote.
func (a *App) tellNews(s *session.Session, n *packageNews) {
	options := n.state.query.Options
	m := session.Message{Role: "notice", Content: cutReply(a.Variables.Redact(options.Text), a.resultRoom()), Shown: a.Variables.Redact(options.Shown)}
	if n.run != nil || options.Detail != "" || len(options.Facts) > 0 {
		e := session.Evidence{Kind: "told", Output: m.Content, Title: m.Shown, Detail: options.Detail, Facts: options.Facts}
		if n.run != nil {
			e.ID, e.Command, e.Directory = n.run.ID, a.Variables.Redact(n.run.Command), a.Variables.Redact(n.run.Directory)
		}
		a.hideRow(&e)
		m = e.Message()
	}
	if n.run == nil {
		s.Share(m)
		return
	}
	s.Answer(askedBy(*n.run), m)
	for _, row := range a.writeRows(n.id) {
		s.Share(row)
	}
}

// answerNews tells packages what was saved, and drops what was withdrawn or came from one that is gone. a message
// outlives the call it was sent in.
func (a *App) answerNews() tea.Cmd {
	var cmds []tea.Cmd
	a.tellings = slices.DeleteFunc(a.tellings, func(n *packageNews) bool {
		state := n.state
		if n.told || state.cancelled {
			cmds = append(cmds, a.deliverWorkspaceQuery(workspaceQueryMsg{state: state, data: workspaceQueryResult(state.query, map[string]string{"status": "told"}, nil)}))
			return true
		}
		return state.runtime != a.plugins || !state.runtime.Surfaces().OwnerValid(state.query.Owner, state.query.Lease)
	})
	return tea.Batch(cmds...)
}
