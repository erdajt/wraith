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
	if jobs[index].Record.Session != a.shown.Session.ID {
		return nil, errors.New("only the conversation on screen can start a conversation")
	}
	finish := func(text string) {
		data, _ := json.Marshal(text)
		_ = runtime.CommitInvocation(plugin.InvocationEffect{ID: invocation, Kind: "finish", Data: data})
	}
	if live := a.background[request.Resume]; live != nil {
		cmd, err := a.sendConversation(live, request.Prompt)
		if err == nil {
			finish("queued for conversation " + request.Resume + ", which is still working; its own task reports when it is done")
		}
		return cmd, err
	}
	for _, c := range a.background {
		if c.job == input.Job {
			return nil, errors.New("this tool call already runs a conversation")
		}
	}
	spec := conversationSpec{Prompt: request.Prompt, Notice: request.Notice, Label: request.Label, Fork: request.Fork, Resume: request.Resume}
	c, cmd, err := a.startConversation(spec, func(report conversationReport) { finish(report.text()) })
	if err != nil {
		return nil, err
	}
	c.job = input.Job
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
