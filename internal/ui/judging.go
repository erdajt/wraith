package ui

import (
	"context"
	"slices"
	"time"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/erdajt/wraith/internal/judge"
	"github.com/erdajt/wraith/internal/ollama"
	"github.com/erdajt/wraith/internal/plugin"
	"github.com/erdajt/wraith/internal/session"
)

// judgeMsg carries the answer of the check auto mode makes before a request is put to the user.
type judgeMsg struct {
	owner      *conversation
	serial     uint64
	generation string
	request    *proposal
	reply      string
	err        error
}

// judgeTimeout bounds the check; a check that takes longer asks the user instead.
const judgeTimeout = 30 * time.Second
const judgePhase = "checking the request"

// startJudge asks a separate model call, with a context of its own, whether a request may run unasked.
// the check takes the conversation like any model work: a prompt typed meanwhile is queued, and cancel ends the turn.
func (a *App) startJudge(action judge.Action, request *proposal) tea.Cmd {
	think, err := a.Info.Think("off")
	if err != nil {
		think, _ = a.Info.Think("low")
	}
	input := judge.Input{Messages: a.userWords(), Directory: a.Variables.Redact(a.runDirectory()), Action: action, Mark: session.ID()[:8]}
	call := ollama.Request{
		Model: a.Session.Model, Messages: judge.Request(input), Format: "json", Think: think, KeepAlive: a.Config.KeepAlive,
		Options: ollama.Options{Context: a.contextLimit(), Predict: 256, Threads: a.Config.Threads},
	}

	ctx, cancel := context.WithTimeout(context.Background(), judgeTimeout)
	a.judgeSerial++
	client, m := a.Client, judgeMsg{owner: a.conversation, serial: a.judgeSerial, generation: a.generation, request: request}
	a.cancel, a.busy, a.phase = cancel, true, judgePhase
	go func() {
		defer cancel()
		response, err := client.Chat(ctx, call, nil)
		m.reply, m.err = response.Message.Content, err
		a.post(m)
	}()
	return a.next()
}

// finishJudge frees the conversation, then acts on the answer if the request it was about is still the pending one.
// only a clear "safe" runs the request; an error, a timeout or anything unclear opens the ordinary approval.
func (a *App) finishJudge(m judgeMsg) tea.Cmd {
	if m.serial != a.judgeSerial {
		return nil
	}
	a.busy, a.cancel, a.phase = false, nil, ""
	if a.agentStopped || a.generation != m.generation || a.proposal == nil || a.proposal != m.request {
		return nil
	}

	verdict := judge.Verdict{Word: "unsure", Reason: "the check could not be made"}
	if m.err == nil {
		verdict = judge.Parse(m.reply)
	}
	a.proposal.judged, a.proposal.concern = true, verdict.Reason
	if verdict.Safe() {
		return a.runUnasked()
	}
	cmd := a.offer()
	if a.proposal != nil {
		a.notice = "auto mode asks you: " + verdict.Reason
	}
	return cmd
}

// runUnasked runs the pending request without anybody having decided on it.
func (a *App) runUnasked() tea.Cmd { return a.runPending(false) }

// runPending runs the pending request with no dialog. a command policy still sees it, and can refuse it or change it.
// a request still pending afterwards could not be prepared and never started; both readers are told.
func (a *App) runPending(decided bool) tea.Cmd {
	if a.admission != nil {
		return a.approve(*a.proposal)
	}
	request := a.proposal
	request.asked = decided
	if request.Extension != nil {
		return a.runExtension(*request)
	}
	if a.historyWork != nil {
		return a.runApproved()
	}
	cmd := a.runApproved()
	if a.proposal == request {
		return tea.Batch(cmd, a.notRun(request, "did not run", a.Variables.Redact(a.notice)))
	}
	return cmd
}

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
