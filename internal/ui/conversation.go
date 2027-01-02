package ui

import (
	"context"
	"slices"
	"time"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/erdajt/wraith/internal/ollama"
	"github.com/erdajt/wraith/internal/provider"
	"github.com/erdajt/wraith/internal/runner"
	"github.com/erdajt/wraith/internal/session"
	"github.com/erdajt/wraith/internal/variables"
)

// conversation is one model conversation and the state of the loop that drives it. the workspace embeds the
// one it shows, so loop code reads these fields without naming it. modelWait names the session and the turn, so
// a turn that ended meanwhile is not taken up again; Variables resolves and redacts for this conversation only.
type conversation struct {
	Session session.Session
	Client  *provider.Client
	Info    ollama.Info

	busy, compacting   bool
	titling, titledFor string
	titled             int
	deferred           []deferredChange
	thinkingSince      time.Time
	modelWait          string
	partial            session.Message
	cancel             context.CancelFunc
	phase              string
	streamSerial       uint64
	workingSince       int
	streamStopped      bool
	drafts             *draftStream
	inspection         *menu
	decision           *draftDecision
	activeRun          runner.Record

	captureRoot, captureGeneration string
	captureBoundary                uint64
	generation                     string
	counted                        chatCount
	countedUsed                    int
	countedAt                      time.Time
	agentStopped                   bool
	moving                         string // the session that went on since it last came to rest
	toolCalls, refused             int    // refused counts answers in a row
	moved                          bool
	unread                         bool // the assistant has yet to hear of a call of this answer
	cuts                           int

	calls []*pendingCall

	pendingAgent  bool
	pendingPrompt string

	receiptSession, receiptGeneration string
	owedAfter                         time.Time
	owedConfig                        [32]byte
	owedWhy                           string

	queued      []string
	given       []string // those of queued that the user did not write
	queuedDraft bool
	queuedSaved *string
	admission   *promptAdmission
	recovery    *historyRecovery
	readiness   *historyReadiness
	sharing     *historyShare

	notice string
	popup  *menu
	held   *question
	wary   bool

	Variables variables.Snapshot
	provided  providedValues
	notes     requestNotes

	lacksThink string // the last level a package asked for in vain

	label        string
	run          string
	began        int
	ending       string
	unheardSince time.Time
	failing      bool
	userStopped  string
	declined     string // the turn the user ended by declining a call
	pace         string
	ended        bool
	direct       bool
	started      time.Time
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

// turn names the turn that is under way. a prompt of the user begins another one.
func (c *conversation) turn() string {
	if c.generation == "" {
		c.generation = session.ID()
	}
	return c.generation
}

// working reports whether any conversation has a request, a compaction or a direct run in flight.
func (a *App) working() bool {
	return slices.ContainsFunc(a.conversations(), (*conversation).works)
}

// works reports whether a request, a compaction or a direct run of the conversation is in flight.
func (c *conversation) works() bool {
	return c.busy || c.admission != nil && !c.admission.failed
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
