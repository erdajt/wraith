package ui

import (
	"fmt"
	"slices"
	"strings"
	"unicode/utf8"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/erdajt/wraith/internal/contextual"
	"github.com/erdajt/wraith/internal/runner"
	"github.com/erdajt/wraith/internal/session"
)

// outputExcerpt bounds output to the current evidence budget without splitting utf-8 characters.
func (a *App) outputExcerpt(output string) string {
	output = clean(output)
	budget := min(a.Config.Execution.OutputContext, max(256, (a.contextLimit()-a.reserve())/4))
	if len(output) <= budget {
		return output
	}

	for budget > 0 && !utf8.RuneStart(output[budget]) {
		budget--
	}
	return output[:budget] + "\n[cut here to fit the context]"
}

func (a *App) canShareRun(r runner.Record) bool {
	return !r.Finished.IsZero() && !slices.Contains(a.Session.SharedRuns, r.ID)
}

// publishSharedRun persists explicit permission before adding evidence to its accepted conversation.
func (a *App) publishSharedRun(r runner.Record) tea.Cmd {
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
		a.notice = "output sharing could not be saved · open /history and share again"
		return nil
	}

	evidence := a.commandEvidence(r)
	candidate := a.Session.Clone()
	candidate.SharedRuns = append(candidate.SharedRuns, r.ID)
	if !slices.Contains(candidate.DeliveredRuns, r.ID) {
		candidate.DeliveredRuns = append(candidate.DeliveredRuns, r.ID)
	}
	candidate.Answer(askedBy(r), evidence.Message())
	if err := a.Store.Save(candidate); err != nil {
		a.notice = "chat save failed · output remains in /history; open it and share again"
		return nil
	}
	a.Session = candidate
	a.forgetRun(r.ID)
	a.notice = "command output shared"

	if r.Status == "cancelled" {
		return nil
	}
	cmd := a.advanceHistory()
	return tea.Batch(cmd, a.continueShared())
}

// continueShared lets the assistant go on from what the user shared. that makes a turn that was stopped, or that a
// resumed conversation never had, a live one: its reply may ask for tools and is not lost when it has to wait.
func (a *App) continueShared() tea.Cmd {
	a.revive()
	return a.continueEvidence()
}

// revive makes the turn a live one again, or begins one.
func (a *App) revive() {
	a.agentStopped = false
	a.turn()
	a.goOn(a.made())
}

// continueEvidence starts a model response to newly available evidence. every pending notice and a receipt for every
// command still waited on are stored first, so the model sees the whole state. a call that cannot start stays owed, and
// nothing on screen is closed for it.
func (a *App) continueEvidence() tea.Cmd {
	if a.admission != nil || a.queuedDraft || a.unsavedDecision() {
		return nil
	}
	a.owe()
	if a.taken() != nil || a.historyWork != nil || a.held != nil || a.withheld() != "" {
		return nil
	}
	if len(a.queued) > 0 {
		a.admission = &promptAdmission{session: a.Session.ID, directAt: -1}
		return a.advancePrompt()
	}
	if !a.storeDeliveries() {
		return nil
	}
	candidate := a.Session.Clone()
	released := a.releaseAwaited(&candidate)
	if len(released) > 0 {
		if err := a.Store.Save(candidate); err != nil {
			a.notice = "conversation save failed: " + err.Error()
			a.pause()
			return nil
		}
		a.Session = candidate
		for _, id := range released {
			delete(a.awaited, id)
		}
	}
	if cmd, taken := a.nextCall(); taken {
		return cmd
	}

	popup := a.popup
	a.popup = nil
	cmd := a.startChat()
	switch {
	case a.busy || a.popup != nil || a.held != nil || a.demo:
		a.receiptSession, a.receiptGeneration = "", ""
	case a.provided.asking != nil || a.notes.asking != nil:
		a.popup = popup
	default:
		a.popup, a.pendingAgent = popup, false
		a.pause()
	}
	return cmd
}

// resultRoom is how many bytes of what ended the assistant is given.
func (a *App) resultRoom() int {
	return min(a.Config.Execution.OutputContext, max(256, (a.contextLimit()-a.reserve())/4))
}

// commandEvidence builds redacted command evidence with bounded head and tail output when sharing permits it.
// lines are kept whole, with room set aside for the line that names a gap so the end is never cut for it.
// a conversation's progress lines are left out: its notice carries the report and the rest is read on demand.
func (a *App) commandEvidence(r runner.Record) session.Evidence {
	evidence := session.Evidence{ID: r.ID, Kind: "result", Title: r.Title, Command: a.Variables.Redact(r.Command), Tool: toolName(r), Changed: r.Changed, Directory: a.Variables.Redact(r.Directory), Status: r.Status, Stopped: r.StopCause, ExitCode: r.ExitCode, Hidden: r.OutputHidden || !r.ShareOutput}
	if evidence.Hidden {
		return evidence
	}

	query := runner.Query{Limit: 40}
	if r.Delegated {
		query.Pattern, query.Regex = "^([^"+strings.TrimSpace(progressMark)+"]|$)", true
	}
	page, err := runner.ReadOutput(r, query, a.Variables)
	if err != nil {
		evidence.Error = "output unavailable"
		return evidence
	}
	evidence.Stats = &page.Stats

	budget := a.resultRoom() - 48
	size := func(lines []runner.OutputLine) (n int) {
		for _, line := range lines {
			n += len(clean(line.Text)) + 1
		}
		return n
	}
	head, tail, end := page.Lines, []runner.OutputLine(nil), int64(0)
	switch {
	case r.Delegated:
	case page.Next != 0:
		end = int64(page.Stats.RetainedLines)
		if r.Truncated && r.TailOffset > 0 {
			end = r.TailLine + int64(strings.Count(r.Tail, "\n"))
		}
		if rest, err := runner.ReadOutput(r, runner.Query{From: max(page.Next, end-19), Limit: 20}, a.Variables); err == nil && len(rest.Lines) > 0 && rest.Next == 0 {
			tail, end = rest.Lines, rest.Lines[len(rest.Lines)-1].Number
		}
	case len(head) > 0:
		end = head[len(head)-1].Number
		if size(head) > budget {
			keep := min(20, len(head)/2)
			head, tail = head[:len(head)-keep], head[len(head)-keep:]
		}
	}
	for len(head) > 1 && size(head) > budget/2 && size(head)+size(tail) > budget {
		head = head[:len(head)-1]
	}
	for len(tail) > 0 && size(head)+size(tail) > budget {
		tail = tail[1:]
	}

	var output strings.Builder
	for _, line := range head {
		output.WriteString(line.Text + "\n")
	}
	if len(head) > 0 {
		evidence.Lines = end
		switch from := head[len(head)-1].Number + 1; {
		case len(tail) > 0 && tail[0].Number > from:
			evidence.GapFrom, evidence.GapTo = from, tail[0].Number-1
			fmt.Fprintf(&output, "[lines %d-%d not shown]\n", evidence.GapFrom, evidence.GapTo)
		case len(tail) == 0 && end >= from:
			evidence.GapFrom, evidence.GapTo = from, end
		case r.Delegated && (page.Next != 0 || len(head) < len(page.Lines)):
			evidence.GapFrom = from
		}
	}
	for _, line := range tail {
		output.WriteString(line.Text + "\n")
	}

	evidence.Error, evidence.Output, evidence.File = a.Variables.Redact(r.Error), a.outputExcerpt(output.String()), a.outputFile(r)
	return evidence
}

// finishedEvidence reports the end of a job the model had moved on from, with the last lines of its output:
// they say how it went, and the rest is read on demand.
func (a *App) finishedEvidence(r runner.Record) session.Evidence {
	evidence := session.Evidence{ID: r.ID, Kind: "finished", Title: r.Title, Command: a.Variables.Redact(r.Command), Tool: toolName(r), Changed: r.Changed, Directory: a.Variables.Redact(r.Directory), Status: r.Status, Stopped: r.StopCause, ExitCode: r.ExitCode, Hidden: r.OutputHidden || !r.ShareOutput, Error: a.Variables.Redact(r.Error), File: a.outputFile(r)}
	if evidence.Hidden {
		return evidence
	}
	end, err := runner.ReadOutput(r, runner.Query{Limit: 1}, a.Variables)
	if err != nil {
		return evidence
	}
	page, err := runner.ReadOutput(r, runner.Query{From: max(1, end.Stats.LastLine-9), Limit: 10}, a.Variables)
	if err != nil {
		return evidence
	}
	lines, budget, size := page.Lines, min(2048, a.resultRoom()), 0
	for _, line := range lines {
		size += len(clean(line.Text)) + 1
	}
	for len(lines) > 1 && size > budget {
		size -= len(clean(lines[0].Text)) + 1
		lines = lines[1:]
	}
	var output strings.Builder
	for _, line := range lines {
		output.WriteString(line.Text + "\n")
	}
	evidence.Stats, evidence.Lines, evidence.Output = &page.Stats, end.Stats.LastLine, a.outputExcerpt(output.String())
	if len(lines) > 0 && lines[0].Number > 1 {
		evidence.GapFrom, evidence.GapTo = 1, lines[0].Number-1
	}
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

// nextCall takes up the next call of an answer that made several: it becomes an answer of its own, as if the
// assistant had asked for it now, and no model call is spent between the two.
func (a *App) nextCall() (tea.Cmd, bool) {
	if a.taken() != nil || len(a.calls) == 0 || a.agentStopped {
		return nil, false
	}
	next := a.calls[0]
	call, err := contextual.RedactCall(next.Call, a.Variables.Redact, a.Session.RunIDs())
	if err != nil {
		a.calls = a.calls[1:]
		a.news("one of the requests in that answer did not start: its private values could not be hidden.", "", a.notice)
		return a.nextCall()
	}
	call.ID = "call_" + session.ID()
	candidate := a.Session.Clone()
	candidate.Add(session.Message{Role: "assistant", Call: &call})
	if err := a.Store.Save(candidate); err != nil {
		a.notice = "conversation save failed: " + err.Error()
		return nil, false
	}
	a.Session, next.Call, next.taken = candidate, call, true
	a.receiptSession, a.receiptGeneration = "", ""
	return a.act(), true
}

// dropWaiting forgets the calls of an answer that were not taken up yet and says so in the conversation.
func (a *App) dropWaiting(why string) {
	dropped := len(a.waitingCalls())
	if dropped == 0 {
		return
	}
	a.calls = a.calls[:len(a.calls)-dropped]
	a.news(fmt.Sprintf("%d more of the requests in that answer did not start: %s.", dropped, why), "", a.notice)
}
