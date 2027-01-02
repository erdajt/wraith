package ui

import (
	"cmp"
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

const (
	requestTimeout = 2 * time.Second
	maxNotes       = 8
	promptShown    = 64 << 10
)

// requestNotes is what packages add to the next request. ready holds until a request has started with it or its prompt
// is taken back. prompt is what they were asked about, and think the level the last of them asked for.
type requestNotes struct {
	session string
	intent  *promptAdmission
	prompt  string
	asking  context.CancelFunc
	ready   bool
	notices []requestNote
	think   string
}

// requestAnswer is what one package says to a request.
type requestAnswer struct {
	Notices []requestNote `json:"notices"`
	Think   string        `json:"think"`
}

// requestNote is a message a package adds to a request. one with a key is told once.
type requestNote struct {
	Text  string `json:"text"`
	Shown string `json:"shown"`
	Key   string `json:"key"`
	After bool   `json:"after"`
}

// askRequests asks packages what to add to the request that starts now, and reports whether it can go on. when they
// have answered it is taken on again. nothing they do holds it back: one that fails or is slow adds nothing. a prompt that
// was added to meanwhile is asked about anew.
func (a *App) askRequests(continues bool) (tea.Cmd, bool) {
	prompt, written := "", ""
	if !continues {
		prompt, written = a.queuedPrompt(), a.writtenPrompt()
	}
	if a.notes.session != a.Session.ID || a.notes.intent != a.admission && a.admission != nil || !continues && a.notes.prompt != prompt {
		a.dropNotes()
	}
	if a.notes.ready || a.notes.asking != nil || a.plugins == nil {
		return nil, a.notes.asking == nil
	}
	hooks := a.plugins.Requests()
	if len(hooks) == 0 {
		return nil, true
	}
	data, err := json.Marshal(map[string]any{
		"session": a.Session.ID, "parent": a.Session.Parent, "direct": a.direct, "on_screen": a.onScreen(), "continues": continues,
		"prompt": snapshotText(a.Variables.Redact(written), promptShown), "compactions": a.Session.Compactions,
	})
	if err != nil {
		return nil, true
	}

	ctx, cancel := context.WithCancel(context.Background())
	a.notes = requestNotes{session: a.Session.ID, intent: a.admission, prompt: prompt, asking: cancel}
	owner, open, answers := a.conversation, len(hooks), make([]requestAnswer, len(hooks))
	settle := func(i int, data json.RawMessage, err error) {
		if err == nil {
			answers[i], err = readRequestAnswer(data, plugin.PackageOf(hooks[i].Owner))
		}
		if err != nil {
			owner.notice = hooks[i].Name + " added nothing to the request: " + clean(a.Variables.Redact(err.Error()))
		}
		if open--; open == 0 {
			cancel()
			owner.notes.asking, owner.notes.ready = nil, true
			for _, answer := range answers {
				owner.notes.notices = append(owner.notes.notices, answer.Notices...)
				owner.notes.think = cmp.Or(answer.Think, owner.notes.think)
			}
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
			if owner.ended || owner.notes.session != owner.Session.ID {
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

// queuedPrompt is what the next request begins with.
func (a *App) queuedPrompt() string { return strings.Join(a.queued, "\n\n") }

// writtenPrompt is what of it the user wrote, and not the assistant or a package.
func (a *App) writtenPrompt() string {
	return strings.Join(slices.DeleteFunc(slices.Clone(a.queued), func(text string) bool { return slices.Contains(a.given, text) }), "\n\n")
}

// readRequestAnswer reads what a package says to a request: what it adds and how the model should think. the keys of its
// notices are its own, as those of what it tells a conversation.
func readRequestAnswer(data json.RawMessage, name string) (requestAnswer, error) {
	var said requestAnswer
	if plugin.ReadAnswer(data, &said) != nil || len(said.Notices) > maxNotes || len(said.Think) > 32 {
		return requestAnswer{}, errors.New("it gave no valid answer")
	}
	for i, n := range said.Notices {
		if strings.TrimSpace(n.Text) == "" || !plugin.ValidKey(n.Key) {
			return requestAnswer{}, errors.New("a notice needs a text, and a key of one short line")
		}
		if n.Key != "" {
			said.Notices[i].Key = name + ":" + n.Key
		}
	}
	return said, nil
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

// thinkAsked is the level a package asked for with the request that starts now, or else the one that is set. a level the
// model does not have changes nothing, and the user is told once.
func (a *App) thinkAsked(set any) any {
	level := a.notes.think
	if level == "" {
		return set
	}
	asked, err := a.Info.Think(level)
	if err == nil {
		return asked
	}
	if lacks := a.Session.Model + " has no thinking level " + clean(level); lacks != a.lacksThink {
		a.lacksThink, a.notice = lacks, lacks+" · a package asked for it"
	}
	return set
}

// dropNotes forgets what was made for a request that does not start.
func (a *App) dropNotes() {
	if a.notes.asking != nil {
		a.notes.asking()
	}
	a.notes = requestNotes{}
}
