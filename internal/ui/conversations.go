package ui

import (
	"errors"
	"fmt"
	"strings"
	"time"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/erdajt/wraith/internal/plugin"
	"github.com/erdajt/wraith/internal/session"
)

// maxBackground bounds the conversations that run beside the one on screen.
const maxBackground = 8

// conversationSpec is what an extension asks for when it starts a conversation beside the one on screen.
type conversationSpec struct {
	// Prompt is the first user message.
	Prompt string
	// Notice is an optional row written before the prompt in wraith's own voice.
	Notice string
	// Label is a short name shown wherever the conversation needs the user.
	Label string
	// Fork starts from a copy of the conversation on screen instead of an empty one.
	Fork bool
}

// conversationEvent tells the owner of a background conversation what it came to.
type conversationEvent struct {
	// Kind is turn, waiting or stopped.
	Kind    string
	Session string
	// Reply is the last reply of a turn, and Complete says the turn ended on it
	// rather than on a failure, a declined request or a limit.
	Reply    string
	Complete bool
	// Notice is what that conversation's status line says.
	Notice string
	// Label names the question that waits for the user.
	Label string
	// Running counts the jobs of the conversation that have not finished.
	Running int
}

// startConversation creates a conversation beside the one on screen and sends its first prompt.
// it shares the workspace's provider, privacy rules, budget, approvals and jobs, and nothing of the screen.
func (a *App) startConversation(spec conversationSpec) (*conversation, tea.Cmd, error) {
	prompt := strings.TrimSpace(spec.Prompt)
	switch {
	case a.demo:
		return nil, nil, errors.New("demo mode does not send prompts")
	case a.loading:
		// the new conversation takes over what is known about the model, which is not known yet.
		return nil, nil, errors.New("the model is still loading")
	case prompt == "":
		return nil, nil, errors.New("a conversation needs a prompt")
	case len(a.background) >= maxBackground:
		return nil, nil, fmt.Errorf("%d conversations are already running beside this one", maxBackground)
	}

	parent := a.shown
	s := session.New(parent.Session.Model)
	if spec.Fork {
		// the copy holds what the parent has saved; jobs and their pending results stay the parent's.
		s = parent.Session.Clone()
		s.ID, s.Created, s.Updated = session.ID(), time.Now().UTC(), time.Now().UTC()
		s.Draft, s.SharedRuns, s.DeliveredRuns, s.Declines = "", nil, nil, 0
		if n := len(s.Messages); n > 0 && s.Messages[n-1].Interrupted {
			s.Messages = s.Messages[:n-1]
		}
	}
	s.Provider, s.Directory = parent.Session.Provider, parent.Session.Directory
	s.Parent, s.Label, s.Title = parent.Session.ID, spec.Label, "untitled"
	if spec.Label != "" {
		s.Title = spec.Label
	}
	if spec.Notice != "" {
		s.Messages = append(s.Messages, session.Message{Role: "notice", Content: spec.Notice})
	}

	c := &conversation{
		Session: s, Client: parent.Client, Info: parent.Info,
		Variables: parent.Variables, variableInventory: parent.variableInventory,
		label: spec.Label, events: make(chan conversationEvent, 16), reported: -1,
		agentStopped: true, queued: []string{prompt},
	}
	if a.background == nil {
		a.background = map[string]*conversation{}
	}
	a.background[s.ID] = c
	return c, a.within(c, func() tea.Cmd {
		a.bind()
		return a.sendQueued()
	}), nil
}

// bind gives a background conversation a client for its own session and provider on the live runtime.
func (a *App) bind(runtimes ...*plugin.Runtime) {
	c := a.Config
	if a.Session.Provider != "" {
		c.Provider = a.Session.Provider
	}
	client := a.providerClient(c, runtimes...)
	client.Client = a.Client.Client
	a.Client = client
}

// rebind follows a runtime or config change in every background conversation.
func (a *App) rebind(runtimes ...*plugin.Runtime) {
	for _, c := range a.background {
		a.within(c, func() tea.Cmd {
			a.bind(runtimes...)
			return nil
		})
	}
}

// sendConversation gives a background conversation another prompt: at once when it rests, with its next call otherwise.
func (a *App) sendConversation(c *conversation, text string) (tea.Cmd, error) {
	text = strings.TrimSpace(text)
	switch {
	case c == nil || c.ended:
		return nil, errors.New("the conversation has ended")
	case text == "":
		return nil, errors.New("a prompt is required")
	case len(c.queued) >= maxQueued:
		return nil, fmt.Errorf("%d prompts are already queued", maxQueued)
	}
	c.queued = append(c.queued, text)
	return a.within(c, a.sendQueued), nil
}

// stopConversation ends a background conversation for good: its request, the jobs its assistant started
// and anything it was waiting to ask. what it had written so far stays saved.
func (a *App) stopConversation(c *conversation, reason string) {
	if c == nil || c.ended {
		return
	}
	a.within(c, func() tea.Cmd {
		a.stopAgent("extension")
		a.queued, a.popup = nil, nil
		if a.cancel != nil && a.busy {
			a.cancel()
		}
		if a.jobs != nil {
			a.jobs.CancelSession(a.Session.ID, "extension")
		}
		return nil
	})
	delete(a.background, c.Session.ID)
	c.emit(conversationEvent{Kind: "stopped", Session: c.Session.ID, Notice: reason})
	c.ended = true
	a.unlend()
	c.flush()
	close(c.events)
}

// settle reports what a background conversation has come to: a question that waits for the user, once,
// and each time it comes to rest, the reply it rests on.
func (a *App) settle() tea.Cmd {
	c := a.conversation
	if c.events == nil || c.ended {
		return nil
	}
	if a.held != c.announced {
		c.announced = a.held
		if a.held != nil {
			c.emit(conversationEvent{Kind: "waiting", Session: a.Session.ID, Label: a.held.label, Notice: a.notice})
		}
	}
	if running, rests := a.resting(); rests && len(a.Session.Messages) != c.reported {
		c.reported = len(a.Session.Messages)
		event := conversationEvent{Kind: "turn", Session: a.Session.ID, Notice: a.notice, Running: running}
		if n := len(a.Session.Messages); n > 0 && a.Session.Messages[n-1].Role == "assistant" {
			event.Reply = a.Session.Messages[n-1].Content
			event.Complete = !a.Session.Messages[n-1].Interrupted && !a.agentStopped
		}
		c.emit(event)
	}
	c.flush()
	return nil
}

// resting reports whether the current conversation has nothing left that would make another model call by itself,
// and how many of its jobs still run. a job that runs in the background does not keep it from resting:
// its result starts a new turn when it arrives.
func (a *App) resting() (int, bool) {
	rests := !a.busy && a.pendingTool == nil && a.proposal == nil && a.held == nil && a.outputRead == nil &&
		len(a.queued) == 0 && !a.pendingAgent && a.pendingPrompt == ""
	if a.receiptSession == a.Session.ID && a.receiptGeneration == a.generation && !a.agentStopped {
		// a model call is owed.
		rests = false
	}
	for _, record := range a.pendingRuns {
		if record.Session == a.Session.ID {
			// a finished job has not been stored yet.
			rests = false
		}
	}
	running := 0
	if a.jobs != nil {
		for _, job := range a.jobs.Snapshot() {
			if job.Record.Session != a.Session.ID || !job.Record.Finished.IsZero() {
				continue
			}
			running++
			if _, waited := a.awaited[job.Record.ID]; waited {
				rests = false
			}
		}
	}
	return running, rests
}

// asker puts the name of a background conversation in front of the title of a dialog it raised,
// so the user can tell whose request they are answering.
func (a *App) asker(title string) string {
	if a.label == "" {
		return title
	}
	return a.label + " · " + title
}

// keepPartial saves the reply a conversation was in the middle of as interrupted, when the workspace closes under it.
func (a *App) keepPartial() tea.Cmd {
	if !a.busy || a.compacting || a.partial.Content == "" && a.partial.Thinking == "" {
		return nil
	}
	candidate, partial := a.Session.Clone(), a.partial
	partial.Interrupted = true
	candidate.Messages = append(candidate.Messages, partial)
	if err := a.Store.Save(candidate); err == nil {
		a.Session = candidate
	}
	return nil
}

// emit queues an event for the owner; flush hands over as many as the owner is ready to take.
func (c *conversation) emit(event conversationEvent) {
	if !c.ended {
		c.unsent = append(c.unsent, event)
	}
}

func (c *conversation) flush() {
	for len(c.unsent) > 0 {
		select {
		case c.events <- c.unsent[0]:
			c.unsent = c.unsent[1:]
		default:
			return
		}
	}
}
