package ui

import (
	"encoding/json"
	"errors"
	"slices"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/erdajt/wraith/internal/plugin"
	"github.com/erdajt/wraith/internal/runner"
)

// runConversation starts the conversation a delegated tool call asked for; its report finishes that call.
// what the call says is stored with private values as references, and the job's output names the conversation at once.
func (a *App) runConversation(runtime *plugin.Runtime, invocation string, request plugin.ConversationRequest) (tea.Cmd, error) {
	start, err := runtime.InvocationStart(invocation)
	if err != nil {
		return nil, err
	}
	var input struct {
		Job string `json:"job_id"`
	}
	if start.Binding.Kind != "tool" || json.Unmarshal(start.Data, &input) != nil {
		return nil, errors.New("a conversation runs only inside a tool call")
	}
	jobs := a.jobs.Snapshot()
	index := slices.IndexFunc(jobs, func(job runner.Job) bool { return job.Record.ID == input.Job })
	if index < 0 || !jobs[index].Record.Delegated || !jobs[index].Record.Finished.IsZero() {
		return nil, errors.New("a conversation needs a running tool registered with background = true")
	}
	if jobs[index].Record.Session != a.root().Session.ID {
		return nil, errors.New("only the user's own conversation can start a conversation")
	}
	write := func(kind, text string) {
		data, _ := json.Marshal(text)
		_ = runtime.CommitInvocation(plugin.InvocationEffect{ID: invocation, Kind: kind, Data: data})
	}
	redact := a.root().Variables.Redact
	if request.Resume != "" {
		id, err := a.agentNamed(request.Resume)
		if err != nil {
			return nil, err
		}
		request.Resume = id
	}
	if live := a.background[request.Resume]; live != nil {
		if live.Session.Parent != a.root().Session.ID {
			return nil, errors.New("this conversation has no conversation " + request.Resume)
		}
		who := spoken(live.Session.Label, live.Session.ID)
		deciding, asked := live.popup != nil, live.held != nil
		cmd, err := a.sendConversation(live, redact(request.Prompt), request.Interrupt)
		switch {
		case err != nil:
		case request.Interrupt && deciding:
			write("finish", who+" has a request before the user, who is deciding on it now; nothing takes that from them. this prompt is first in line and "+who+" reads it as soon as the user has answered; its own task reports when it is done")
		case request.Interrupt && asked:
			write("finish", who+" was waiting for the user to answer a request, which is now withdrawn and did not run; it was given this prompt instead, and its own task reports when it is done")
		case request.Interrupt:
			write("finish", who+" was interrupted and given this prompt instead; its own task reports when it is done")
		default:
			write("finish", "queued for "+who+", which is still working; its own task reports when it is done")
		}
		return cmd, err
	}
	for _, c := range a.background {
		if c.job == input.Job {
			return nil, errors.New("this tool call already runs a conversation")
		}
	}
	spec := conversationSpec{
		Prompt: redact(request.Prompt), Notice: redact(request.Notice), Label: redact(request.Label),
		Fork: request.Fork, Resume: request.Resume, Job: input.Job,
	}
	c, cmd, err := a.startConversation(spec, func(report conversationReport) { write("finish", report.text()) })
	if err != nil {
		return nil, err
	}
	write("emit", spoken(c.Session.Label, c.Session.ID)+" started")
	c.told, c.progress = len(c.Session.Messages), func(lines string) { write("emit", lines) }
	return cmd, nil
}

// jobEnded reports whether the job a conversation works for has finished or is no longer known.
func (a *App) jobEnded(id string) bool {
	for _, job := range a.jobs.Snapshot() {
		if job.Record.ID == id {
			return !job.Record.Finished.IsZero()
		}
	}
	return true
}
