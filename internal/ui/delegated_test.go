package ui

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"slices"
	"strings"
	"testing"
	"time"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/erdajt/wraith/internal/ollama"
	"github.com/erdajt/wraith/internal/runner"
)

type workspaceProgram struct {
	transportProgram
	first tea.Cmd
}

// onLoop is work a test hands to the application loop, which owns the workspace state.
type onLoop struct {
	work func() tea.Cmd
	done chan struct{}
}

func (p *workspaceProgram) Init() tea.Cmd {
	return tea.Batch(p.transportProgram.Init(), p.app.ticker(), p.first)
}

func (p *workspaceProgram) Update(msg tea.Msg) (tea.Model, tea.Cmd) {
	if step, ok := msg.(onLoop); ok {
		cmd := step.work()
		close(step.done)
		return p, cmd
	}
	_, cmd := p.transportProgram.Update(msg)
	return p, cmd
}

// runWorkspace runs the application loop with its ticks until work returns; loop runs a step inside that loop.
func runWorkspace(t *testing.T, a *App, first tea.Cmd, work func(ctx context.Context, loop func(func() tea.Cmd)) error, input ...io.Reader) {
	t.Helper()
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	model := &workspaceProgram{first: first}
	var in io.Reader
	if len(input) > 0 {
		in = input[0]
	}
	program := tea.NewProgram(model, tea.WithContext(ctx), tea.WithInput(in), tea.WithOutput(io.Discard), tea.WithoutRenderer(), tea.WithoutSignalHandler())
	model.app, model.work = a, func() error {
		return work(ctx, func(step func() tea.Cmd) {
			done := make(chan struct{})
			program.Send(onLoop{step, done})
			select {
			case <-done:
			case <-ctx.Done():
			}
		})
	}
	if _, err := program.Run(); err != nil || model.err != nil {
		t.Fatalf("the workspace did not get there: %v %v", err, model.err)
	}
}

// modelCalls answers every model call through reply and hands what was sent to the test.
func modelCalls(a *App, reply func(all string) string) <-chan string {
	seen := make(chan string, 32)
	a.Client.HTTP.Transport = transport(func(r *http.Request) (*http.Response, error) {
		if strings.HasPrefix(r.URL.Path, "/api/") && r.URL.Path != "/api/chat" {
			return response(`{"models":[{"name":"test-model"}],"done":true}`), nil
		}
		var body ollama.Request
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
			return nil, err
		}
		all := ""
		for _, m := range body.Messages {
			all += m.Content + "\n"
		}
		seen <- all
		content, _ := json.Marshal(reply(all))
		return response(`{"done":true,"message":{"role":"assistant","content":` + string(content) + `}}`), nil
	})
	return seen
}

// sent waits for a model call that mentions text.
func sent(ctx context.Context, seen <-chan string, text string) error {
	for {
		select {
		case all := <-seen:
			if strings.Contains(all, text) {
				return nil
			}
		case <-ctx.Done():
			return ctx.Err()
		}
	}
}

// TestBackgroundToolReportsWithItsCompletionNotice gives the model a receipt at once and the report when it is done.
func TestBackgroundToolReportsWithItsCompletionNotice(t *testing.T) {
	a := pluginFixture(t, `wraith.tools.register("survey",{
 description="survey the area",background=true,parameters={type="object"},
 run=function(ctx)
  local id=ctx.invocation.id
  wraith.schedule(function() wraith.invocation.finish(id,"all quiet\nnothing found") end)
 end
})`)
	seen := modelCalls(a, func(string) string { return "noted" })
	var w waits
	a.gates = []gate{w.gate()}
	requestsTool(a, "survey", `{}`)
	first := w.settle(decision{Verdict: "allow"}, nil)
	jobs := a.jobs.Snapshot()
	if len(jobs) != 1 {
		t.Fatalf("%d jobs: %q", len(jobs), a.notice)
	}
	id := jobs[0].Record.ID
	if n := len(a.Session.Messages); n == 0 || a.Session.Messages[n-1].Evidence == nil || a.Session.Messages[n-1].Evidence.Kind != "started" {
		t.Fatal("the model was not given a receipt at once")
	}

	runWorkspace(t, a, first, func(ctx context.Context, _ func(func() tea.Cmd)) error { return sent(ctx, seen, "nothing found") })
	record, err := a.history().Load(id)
	if err != nil || !record.Delegated || !record.Detached || record.Output != "all quiet\nnothing found\n" {
		t.Fatalf("the report was not kept as plain text: %+v %v", record, err)
	}
}

// call makes one call of a model tool that nobody decides on, and returns its job and what must run next.
func call(t *testing.T, a *App, tool, arguments string) (string, tea.Cmd) {
	t.Helper()
	known := map[string]bool{}
	for _, job := range a.jobs.Snapshot() {
		known[job.Record.ID] = true
	}
	started := requestsTool(a, tool, arguments)
	for _, job := range a.jobs.Snapshot() {
		if !known[job.Record.ID] {
			return job.Record.ID, started
		}
	}
	t.Errorf("%s was neither proposed nor started: %q", tool, a.notice)
	return "", nil
}

// idle waits until the conversation on screen has no reply in flight.
func idle(ctx context.Context, a *App, loop func(func() tea.Cmd)) error {
	polling := time.NewTicker(5 * time.Millisecond)
	defer polling.Stop()
	for {
		busy := true
		loop(func() tea.Cmd {
			busy = a.busy
			return nil
		})
		if !busy {
			return nil
		}
		select {
		case <-polling.C:
		case <-ctx.Done():
			return ctx.Err()
		}
	}
}

// published reports whether the manager stopped listing a job as running, which follows the save of its record.
func published(a *App, id string) bool {
	return !slices.ContainsFunc(a.jobs.Snapshot(), func(job runner.Job) bool {
		return job.Record.ID == id && job.Record.Finished.IsZero()
	})
}

// finished waits for a job to end and returns its saved record.
func finished(ctx context.Context, a *App, id string) (runner.Record, error) {
	polling := time.NewTicker(5 * time.Millisecond)
	defer polling.Stop()
	for {
		if record, err := a.history().Load(id); err == nil && !record.Finished.IsZero() && published(a, id) {
			return record, nil
		}
		select {
		case <-polling.C:
		case <-ctx.Done():
			return runner.Record{}, ctx.Err()
		}
	}
}
