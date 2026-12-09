package ui

import (
	"fmt"
	"slices"
	"strings"
	"time"
	"unicode/utf8"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/erdajt/wraith/internal/ollama"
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
	return output[:budget] + "\n[cut here to fit the context]"
}

// shareRun persists explicit output-sharing permission and adds command evidence to the session.
func (a *App) shareRun(r runner.Record) tea.Cmd {
	if r.Finished.IsZero() {
		a.notice = "wait for the command to finish before sharing"
		return nil
	}
	if a.busy {
		// shared output is something new for the assistant to read, so it joins once the answer under way is done.
		return a.later("share "+r.ID, "sharing the output", true, func() tea.Cmd { return a.shareRun(r) })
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
			a.dropFurther("the user sent a new prompt first")
		}
	}
	if cmd, taken := a.takeFurther(); taken {
		return cmd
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
	evidence := session.Evidence{ID: r.ID, Kind: "result", Title: r.Title, Command: a.Variables.Redact(r.Command), Tool: toolName(r), Directory: a.Variables.Redact(r.Directory), Status: r.Status, Stopped: r.StopCause, ExitCode: r.ExitCode, Hidden: r.OutputHidden || !r.ShareOutput}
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

	// whole lines are kept within the context budget: the start, and the end, which says how the command went.
	// the line that names a gap is short; its room is set aside so that the end of the output is never cut for it.
	budget := min(a.Config.Execution.OutputContext, max(256, (a.contextLimit()-a.Config.Predict)/4)) - 48
	size := func(lines []runner.OutputLine) (n int) {
		for _, line := range lines {
			n += len(clean(line.Text)) + 1
		}
		return n
	}
	// end is the number of the last line, when it is known.
	head, tail, end := page.Lines, []runner.OutputLine(nil), int64(0)
	switch {
	case r.Delegated:
		// what follows a conversation's report is read on demand, from where this stops.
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
	evidence := session.Evidence{ID: r.ID, Kind: "finished", Title: r.Title, Command: a.Variables.Redact(r.Command), Tool: toolName(r), Directory: a.Variables.Redact(r.Directory), Status: r.Status, Stopped: r.StopCause, ExitCode: r.ExitCode, Hidden: r.OutputHidden || !r.ShareOutput, Error: a.Variables.Redact(r.Error), File: a.outputFile(r)}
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
	lines, budget, size := page.Lines, min(2048, a.Config.Execution.OutputContext, max(256, (a.contextLimit()-a.Config.Predict)/4)), 0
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

// takeFurther takes up the next request of an answer that made several: it becomes an answer of its own,
// as if the assistant had asked for it now, and no model call is spent between the two.
func (a *App) takeFurther() (tea.Cmd, bool) {
	if len(a.further) == 0 || a.agentStopped {
		return nil, false
	}
	message := session.Message{Role: "assistant", Content: a.further[0]}
	candidate := a.Session.Clone()
	candidate.Messages = append(candidate.Messages, message)
	if err := a.Store.Save(candidate); err != nil {
		a.notice = "conversation save failed: " + err.Error()
		return nil, false
	}
	a.Session, a.further = candidate, a.further[1:]
	// the model is owed nothing yet: its own next request comes before its next answer.
	a.receiptSession, a.receiptGeneration = "", ""
	return a.act(streamMsg{Chunk: ollama.Response{Message: message}}), true
}

// dropFurther forgets the requests of an answer that were not taken up yet and says so in the conversation.
func (a *App) dropFurther(why string) {
	dropped := len(a.further)
	if a.further = nil; dropped == 0 {
		return
	}
	a.unanswered(fmt.Sprintf("%d more of the requests in that answer did not start: %s.", dropped, why), a.notice)
}
