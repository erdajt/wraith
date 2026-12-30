package ui

import (
	"context"
	"encoding/json"
	"errors"
	"slices"
	"strings"
	"time"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/erdajt/wraith/internal/plugin"
	"github.com/erdajt/wraith/internal/session"
)

// packages have this long to say what they add to a request, and may add this many notices each.
const (
	requestTimeout = 2 * time.Second
	maxNotes       = 8
)

// requestNotes is what packages add to the next request of a conversation. asking is set until all have answered or had
// their time, and ready from then on, until a request has started with it or the prompt it was made for is taken back.
type requestNotes struct {
	session string
	intent  *promptAdmission
	asking  context.CancelFunc
	ready   bool
	notices []requestNote
}

// requestNote is a message a package adds before the prompts of a request, or after them. one with a key is told once.
type requestNote struct {
	Text  string `json:"text"`
	Shown string `json:"shown"`
	Key   string `json:"key"`
	After bool   `json:"after"`
}

// askRequests asks packages what to add to the request that starts now, and reports whether it can go on. when they
// have answered it is taken on again. nothing they do holds it back: one that fails or is slow adds nothing.
func (a *App) askRequests(continues bool) (tea.Cmd, bool) {
	if a.notes.session != a.Session.ID || a.notes.intent != a.admission && a.admission != nil {
		a.dropNotes()
	}
	if a.notes.ready || a.notes.asking != nil || a.plugins == nil {
		return nil, a.notes.asking == nil
	}
	hooks := a.plugins.Requests()
	if len(hooks) == 0 {
		return nil, true
	}
	data, err := json.Marshal(map[string]any{"session": a.Session.ID, "parent": a.Session.Parent, "direct": a.direct, "on_screen": a.onScreen(), "continues": continues})
	if err != nil {
		return nil, true
	}

	ctx, cancel := context.WithCancel(context.Background())
	a.notes = requestNotes{session: a.Session.ID, intent: a.admission, asking: cancel}
	owner, open, answers := a.conversation, len(hooks), make([][]requestNote, len(hooks))
	settle := func(i int, data json.RawMessage, err error) {
		if err == nil {
			answers[i], err = readNotes(data, plugin.PackageOf(hooks[i].Owner))
		}
		if err != nil {
			owner.notice = hooks[i].Name + " added nothing to the request: " + clean(a.Variables.Redact(err.Error()))
		}
		if open--; open == 0 {
			cancel()
			owner.notes.asking, owner.notes.ready, owner.notes.notices = nil, true, slices.Concat(answers...)
		}
	}
	var cmds []tea.Cmd
	for i, hook := range hooks {
		invocation, err := a.plugins.BeginInvocation(ctx, plugin.InvocationRequest{Binding: hook.Binding(), Data: data, Timeout: requestTimeout})
		if err != nil {
			settle(i, nil, err)
			continue
		}
		cmds = append(cmds, a.awaitPackage(ctx, invocation, func(data json.RawMessage, err error) tea.Cmd {
			if ctx.Err() != nil || owner.ended || owner.notes.session != owner.Session.ID {
				return nil
			}
			return a.within(owner, func() tea.Cmd {
				if settle(i, data, err); !a.notes.ready {
					return nil
				}
				return a.advance()
			})
		}))
	}
	return tea.Batch(cmds...), a.notes.ready
}

// readNotes reads what a package adds to a request. its keys are its own, as those of what it tells a conversation.
func readNotes(data json.RawMessage, name string) ([]requestNote, error) {
	var said struct {
		Notices []requestNote `json:"notices"`
	}
	if plugin.ReadAnswer(data, &said) != nil || len(said.Notices) > maxNotes {
		return nil, errors.New("it gave no valid answer")
	}
	for i, n := range said.Notices {
		if strings.TrimSpace(n.Text) == "" || !plugin.ValidKey(n.Key) {
			return nil, errors.New("a notice needs a text, and a key of one short line")
		}
		if n.Key != "" {
			said.Notices[i].Key = name + ":" + n.Key
		}
	}
	return said.Notices, nil
}

// addNotes puts what packages add around the prompts of a conversation, which begin at first.
func (a *App) addNotes(candidate *session.Session, first int) {
	for _, n := range a.notes.notices {
		if n.Key != "" && slices.Contains(candidate.DeliveredRuns, n.Key) {
			continue
		}
		if n.Key != "" {
			candidate.DeliveredRuns = append(candidate.DeliveredRuns, n.Key)
		}
		m := session.Message{Role: "notice", Content: cutReply(a.Variables.Redact(n.Text), a.resultRoom()), Shown: bounded(n.Shown, a.Variables.Redact)}
		if n.After {
			candidate.Share(m)
			continue
		}
		candidate.Messages = slices.Insert(candidate.Messages, first, m)
		first++
	}
}

// saveNotes adds what packages said to a conversation that goes on without a prompt.
func (a *App) saveNotes() error {
	if len(a.notes.notices) == 0 {
		return nil
	}
	candidate := a.Session.Clone()
	a.addNotes(&candidate, len(candidate.Messages))
	if err := a.Store.Save(candidate); err != nil {
		return err
	}
	a.Session, a.notes.notices = candidate, nil
	return nil
}

// dropNotes forgets what was made for a request that does not start.
func (a *App) dropNotes() {
	if a.notes.asking != nil {
		a.notes.asking()
	}
	a.notes = requestNotes{}
}
