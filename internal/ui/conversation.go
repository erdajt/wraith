package ui

import (
	"context"
	"time"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/erdajt/wraith/internal/contextual"
	"github.com/erdajt/wraith/internal/ollama"
	"github.com/erdajt/wraith/internal/provider"
	"github.com/erdajt/wraith/internal/runner"
	"github.com/erdajt/wraith/internal/session"
	"github.com/erdajt/wraith/internal/variables"
)

// conversation is one model conversation and the state of the loop that drives it:
// its messages, the request in flight, the turn's budgets and whatever the assistant last asked for.
// the workspace embeds the conversation it shows, so loop code reads these fields without naming it.
type conversation struct {
	Session session.Session
	Client  *provider.Client
	Info    ollama.Info

	// the request, compaction or direct run in flight.
	busy, compacting, executing bool
	titling, titledFor          string
	titled                      int
	// deferred holds what the user asked for while the assistant was answering and that waits for the answer.
	deferred []deferredChange
	// thinkingSince is when the reply being written last began to think, for the time shown beside it.
	thinkingSince time.Time
	// modelWait names the turn that goes on by itself once the model has loaded: the model was changed in
	// the middle of it. it is the session and the turn, so a turn that ended meanwhile is not taken up again.
	modelWait     string
	partial       session.Message
	cancel        context.CancelFunc
	phase         string
	streamSerial  uint64
	streamStopped bool
	activeRun     runner.Record

	// the turn: who started it, whether it was stopped, and what it has spent.
	generation             string
	agentStopped           bool
	agentSteps, agentReads int

	// what the assistant asked for and has not been answered yet.
	pendingTool *contextual.ToolRequest
	// further holds the requests the last answer made after its first; each is taken up once the one before
	// it has its result.
	further      []string
	call         *toolCall
	proposal     *proposal
	policySerial uint64
	judgeSerial  uint64
	policyCancel context.CancelFunc

	// work that waits for room in the context.
	pendingAgent  bool
	pendingPrompt string

	// the model call this conversation is owed, and the pause after an attempt that could not start.
	receiptSession, receiptGeneration string
	owedAfter                         time.Time
	owedConfig                        [32]byte

	// prompts the user sent while the conversation was taken.
	queued []string

	// what the conversation shows when it is on screen: its status line, its open menu,
	// and the question the assistant is waiting to ask.
	notice string
	popup  *menu
	held   *question
	// wary marks the next approval as one the user did not open, so it starts on a choice that runs nothing.
	wary bool

	// Variables is the private-value snapshot of this conversation's scopes; it resolves and redacts for this conversation only.
	Variables         variables.Snapshot
	variableInventory string

	// the rest is used only by a conversation an extension started beside the one on screen.
	label  string
	report func(conversationReport)
	job    string
	began  int
	ending string
	ended  bool
	// direct marks an agent the user wrote to themselves; it is told so before the first such prompt.
	direct bool
	// progress writes into the job's output; told counts the messages already written there.
	progress func(string)
	told     int
}

// question is something the assistant needs answered before its conversation can go on.
// open runs before any dialog of the question exists.
type question struct {
	label string
	open  func() tea.Cmd
}

// conversations lists the conversation on screen first, then those running in the background.
func (a *App) conversations() []*conversation {
	return append([]*conversation{a.shown}, a.beside()...)
}

// conversationOf finds the live conversation of a session, if it has one.
func (a *App) conversationOf(session string) *conversation {
	for _, c := range a.conversations() {
		if c.Session.ID == session {
			return c
		}
	}
	return nil
}

// working reports whether any conversation has a request, a compaction or a direct run in flight.
func (a *App) working() bool {
	for _, c := range a.conversations() {
		if c.busy {
			return true
		}
	}
	return false
}

// onScreen reports whether loop code is acting on the conversation the user is looking at.
// it is false only while a background conversation is being driven.
func (a *App) onScreen() bool {
	return a.conversation == a.shown
}

// within runs fn with c as the conversation loop code acts on, and restores the previous one afterwards.
// a nil c means the conversation on screen.
func (a *App) within(c *conversation, fn func() tea.Cmd) tea.Cmd {
	if c == nil || c == a.conversation {
		return fn()
	}
	previous := a.conversation
	a.conversation = c
	defer func() { a.conversation = previous }()
	return fn()
}
