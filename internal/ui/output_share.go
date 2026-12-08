package ui

import (
	"slices"
	"strings"
	"time"
	"unicode/utf8"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/erdajt/wraith/internal/runner"
	"github.com/erdajt/wraith/internal/session"
)

// outputExcerpt bounds output to the current evidence budget without splitting utf-8 characters.
func (a *App) outputExcerpt(output string) string {
	output = clean(output)
	budget := min(a.Config.Execution.OutputContext, max(256, (a.contextLimit()-a.Config.Predict)/4))
	if len(output) <= budget {
		return output
	}

	for budget > 0 && !utf8.RuneStart(output[budget]) {
		budget--
	}
	return output[:budget] + "\n[excerpt truncated; full tracked output is in /history]"
}

// shareRun persists explicit output-sharing permission and adds command evidence to the session.
func (a *App) shareRun(r runner.Record) tea.Cmd {
	if a.busy || r.Finished.IsZero() {
		a.notice = "wait for the command to finish before sharing"
		return nil
	}

	if err := a.refreshVariables(); err != nil {
		a.notice = err.Error()
		return nil
	}
	if slices.Contains(a.Session.SharedRuns, r.ID) {
		a.notice = "this command output is already shared with this chat"
		return nil
	}

	r.ShareOutput, r.OutputHidden = true, false
	if err := a.history().Save(r); err != nil {
		a.notice = "output sharing: " + err.Error()
		return nil
	}

	evidence := a.commandEvidence(r)
	candidate := a.Session.Clone()
	candidate.SharedRuns = append(candidate.SharedRuns, r.ID)
	if !slices.Contains(candidate.DeliveredRuns, r.ID) {
		candidate.DeliveredRuns = append(candidate.DeliveredRuns, r.ID)
	}
	candidate.Messages = append(candidate.Messages, evidence.Message())
	if err := a.Store.Save(candidate); err != nil {
		a.notice = "output remains in /history; chat save failed: " + err.Error()
		return nil
	}
	a.Session = candidate
	delete(a.pendingRuns, r.ID)
	a.notice = "command output shared"

	if r.Status == "cancelled" {
		return nil
	}
	return a.continueEvidence()
}

// continueEvidence starts a model response to newly available evidence.
// every pending notice and a receipt for every command still waited on are stored first, so the model sees the whole state.
// a call that cannot start stays owed, and nothing on screen is closed for it.
func (a *App) continueEvidence() tea.Cmd {
	a.owe()
	if a.held != nil {
		// the waiting question is answered first; the call stays owed and carries what was just added.
		return nil
	}
	if !a.storeRuns() {
		return nil
	}
	candidate := a.Session.Clone()
	released := a.releaseAwaited(&candidate)
	if prompts := a.takeQueued(&candidate); prompts || len(released) > 0 {
		if err := a.Store.Save(candidate); err != nil {
			a.notice = "conversation save failed: " + err.Error()
			a.owedAfter, a.owedConfig = time.Now().Add(10*time.Second), configDigest(a.Config)
			return nil
		}
		a.Session = candidate
		for _, id := range released {
			delete(a.awaited, id)
		}
		if prompts {
			// a prompt from the user gives the turn fresh budgets, as a submitted one does.
			a.queued, a.agentSteps, a.agentReads = nil, 0, 0
		}
	}

	popup := a.popup
	a.popup = nil
	cmd := a.startChat()
	switch {
	case a.busy || a.popup != nil || a.held != nil || a.demo:
		// a request or its compaction started, or the user is being asked or will be.
		a.receiptSession, a.receiptGeneration = "", ""
	default:
		a.popup, a.pendingAgent = popup, false
		a.owedAfter, a.owedConfig = time.Now().Add(10*time.Second), configDigest(a.Config)
	}
	return cmd
}

// commandEvidence builds redacted command evidence with bounded head and tail output when sharing permits it.
func (a *App) commandEvidence(r runner.Record) session.Evidence {
	evidence := session.Evidence{ID: r.ID, Kind: "result", Command: a.Variables.Redact(r.Command), Tool: toolName(r), Directory: a.Variables.Redact(r.Directory), Status: r.Status, Stopped: r.StopCause, ExitCode: r.ExitCode, Hidden: r.OutputHidden || !r.ShareOutput}
	if evidence.Hidden {
		return evidence
	}

	query := runner.Query{Limit: 40}
	if r.Delegated {
		// a conversation's own progress lines are for reading on demand; its notice carries the report.
		query.Pattern, query.Regex = "^([^"+strings.TrimSpace(progressMark)+"]|$)", true
	}
	page, err := runner.ReadOutput(r, query, a.Variables)
	if err != nil {
		evidence.Error = "output unavailable"
		return evidence
	}
	evidence.Stats = &page.Stats
	output := ""
	for _, line := range page.Lines {
		output += line.Text + "\n"
	}

	if r.Truncated && r.TailOffset > 0 {
		tail, err := runner.ReadOutput(r, runner.Query{From: max(r.TailLine+1, r.TailLine+int64(strings.Count(r.Tail, "\n"))-19), Limit: 20}, a.Variables)
		if err == nil {
			recent := ""
			for _, line := range tail.Lines {
				recent += line.Text + "\n"
			}

			gap := "\n[capture gap; retained tail]\n"
			budget := min(a.Config.Execution.OutputContext, max(256, (a.contextLimit()-a.Config.Predict)/4)) - len(gap)
			headLimit := min(len(output), budget/2)
			for headLimit > 0 && headLimit < len(output) && !utf8.RuneStart(output[headLimit]) {
				headLimit--
			}

			tailStart := max(0, len(recent)-(budget-headLimit))
			for tailStart < len(recent) && !utf8.RuneStart(recent[tailStart]) {
				tailStart++
			}
			output = output[:headLimit] + gap + recent[tailStart:]
		}
	}

	evidence.Error, evidence.Output, evidence.File = a.Variables.Redact(r.Error), a.outputExcerpt(output), a.outputFile(r)
	return evidence
}

// toolName returns the model tool a job ran for, or nothing for a shell command.
func toolName(r runner.Record) string {
	name, _ := strings.CutPrefix(r.Source, "extension:")
	if name == r.Source {
		return ""
	}
	return name
}
