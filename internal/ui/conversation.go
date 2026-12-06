package ui

import (
	"context"
	"time"

	"github.com/erdajt/wraith/internal/contextual"
	"github.com/erdajt/wraith/internal/ollama"
	"github.com/erdajt/wraith/internal/provider"
	"github.com/erdajt/wraith/internal/runner"
	"github.com/erdajt/wraith/internal/session"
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
	partial                     session.Message
	cancel                      context.CancelFunc
	phase                       string
	streamSerial                uint64
	streamStopped               bool
	activeRun                   runner.Record

	// the turn: who started it, whether it was stopped, and what it has spent.
	generation             string
	agentStopped           bool
	agentSteps, agentReads int

	// what the assistant asked for and has not been answered yet.
	pendingTool  *contextual.ToolRequest
	outputRead   *outputReadState
	stopping     string
	stopReply    string
	proposal     *proposal
	policySerial uint64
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
}
