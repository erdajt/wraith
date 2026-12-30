package ui

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/erdajt/wraith/internal/ollama"
	"github.com/erdajt/wraith/internal/runner"
	"github.com/erdajt/wraith/internal/session"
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
	if p, err := a.toolOf("survey").propose(a.taken()); err != nil || p.timeout != delegatedTimeout {
		t.Fatalf("a background tool was not given a delegated task's time: %v %q", err, a.notice)
	}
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

const agentTool = `wraith.tools.register("agent",{
 description="hand a task to another conversation",background=true,
 parameters={type="object",properties={prompt={type="string"},resume={type="string"},label={type="string"},interrupt={type="boolean"}},required={"prompt"}},
 run=function(ctx)
  wraith.conversations.run(ctx.invocation.id,ctx.data.arguments)
 end
})`

// delegate approves one call of the agent tool and returns its job and what must run next.
func delegate(t *testing.T, a *App, arguments string) (string, tea.Cmd) {
	t.Helper()
	return call(t, a, "agent", arguments)
}

// call makes one call of a model tool, approving it when it asks, and returns its job and what must run next.
func call(t *testing.T, a *App, tool, arguments string) (string, tea.Cmd) {
	t.Helper()
	known := map[string]bool{}
	for _, job := range a.jobs.Snapshot() {
		known[job.Record.ID] = true
	}
	started := requestsTool(a, tool, arguments)
	if a.proposal != nil {
		id := a.proposal.launch.ID
		return id, a.approvalAction("run")
	}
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

// named reads the conversation a tool call's output says it started.
func named(record runner.Record) string {
	first, _, _ := strings.Cut(record.Output, "\n")
	name, _ := strconv.Unquote(strings.TrimSuffix(strings.TrimPrefix(first, "agent "), " started"))
	return name
}

// started returns the id of the conversation a tool call's output names, once the workspace has stopped.
func started(t *testing.T, a *App, record runner.Record) string {
	t.Helper()
	id, err := a.agentNamed(named(record))
	if err != nil {
		t.Fatalf("the output %q names no conversation this one started: %v", record.Output, err)
	}
	return id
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

// TestDelegatedConversationReportsThroughItsToolCallAndResumes runs a prompt beside the screen for a tool call,
// hands its reply back as that call's result, and continues the same conversation on a later call.
func TestDelegatedConversationReportsThroughItsToolCallAndResumes(t *testing.T) {
	a := pluginFixture(t, agentTool)
	a.Config.Execution.Mode = "manual"
	seen := modelCalls(a, func(all string) string {
		if strings.Contains(all, "background command") {
			return "waiting for the scout"
		}
		if strings.Contains(all, "and then?") {
			return "still nothing"
		}
		return "nothing yet"
	})

	job, first := delegate(t, a, `{"prompt":"look around"}`)
	var record, resumed runner.Record
	var id string
	runWorkspace(t, a, first, func(ctx context.Context, loop func(func() tea.Cmd)) (err error) {
		if record, err = finished(ctx, a, job); err != nil {
			return err
		}
		if err = sent(ctx, seen, "replied\n\nnothing yet"); err != nil {
			return err
		}
		id = named(record)
		if err = idle(ctx, a, loop); err != nil {
			return err
		}
		loop(func() (cmd tea.Cmd) {
			job, cmd = delegate(t, a, `{"prompt":"and then?","resume":"`+id+`"}`)
			return cmd
		})
		resumed, err = finished(ctx, a, job)
		return err
	})
	if record.Status != "completed" || !strings.HasSuffix(record.Output, "\n\nnothing yet\n") || len(a.background) != 0 {
		t.Fatalf("the conversation did not report through its tool call: %+v", record)
	}
	saved, err := a.Store.Load(started(t, a, record))
	if id != "agent" || err != nil || saved.Parent != a.Session.ID || saved.Title != "agent" || saved.Label != "agent" {
		t.Fatalf("the conversation was not saved under its parent: %+v %v", saved, err)
	}
	if len(saved.Messages) != 4 || saved.Messages[2].Content != "and then?" || !strings.HasSuffix(resumed.Output, "still nothing\n") {
		t.Fatalf("the conversation did not continue where it rested: %+v %q", saved.Messages, resumed.Output)
	}
}

// TestStoppingTheToolCallEndsItsConversation cancels the request in flight once the job is stopped.
func TestStoppingTheToolCallEndsItsConversation(t *testing.T) {
	a := pluginFixture(t, agentTool)
	a.Config.Execution.Mode = "manual"
	asked, dropped := make(chan struct{}, 1), make(chan struct{}, 1)
	a.Client.HTTP.Transport = transport(func(r *http.Request) (*http.Response, error) {
		body, _ := io.ReadAll(r.Body)
		if strings.Contains(string(body), "background command") {
			return response(`{"done":true,"message":{"role":"assistant","content":"waiting"}}`), nil
		}
		asked <- struct{}{}
		<-r.Context().Done()
		dropped <- struct{}{}
		return nil, r.Context().Err()
	})
	job, first := delegate(t, a, `{"prompt":"work for a long time"}`)
	var record runner.Record
	runWorkspace(t, a, first, func(ctx context.Context, loop func(func() tea.Cmd)) (err error) {
		for _, step := range []func(){func() { <-asked }, func() { a.jobs.Stop(job, "user") }, func() { <-dropped }} {
			done := make(chan struct{})
			go func() { step(); close(done) }()
			select {
			case <-done:
			case <-ctx.Done():
				return ctx.Err()
			}
		}
		if record, err = finished(ctx, a, job); err != nil {
			return err
		}
		return settled(ctx, loop, func() bool { return len(a.background) == 0 })
	})
	saved, err := a.Store.Load(started(t, a, record))
	if err != nil || saved.Parent != a.Session.ID || record.Status != "cancelled" || strings.Contains(record.Output, "stopped") {
		t.Fatalf("the stopped call did not leave its conversation named and saved: %+v %v", record, err)
	}
}

// TestStopTakesTheIdOfAConversationItStarted stops an agent by the id its report names, without a job id.
func TestStopTakesTheIdOfAConversationItStarted(t *testing.T) {
	a := pluginFixture(t, agentTool+"\n"+inlineTools)
	a.Config.Execution.Mode = "manual"
	asked := make(chan struct{}, 1)
	a.Client.HTTP.Transport = transport(func(r *http.Request) (*http.Response, error) {
		body, _ := io.ReadAll(r.Body)
		if strings.Contains(string(body), "work for a long time") && !strings.Contains(string(body), "background command") {
			asked <- struct{}{}
			<-r.Context().Done()
			return nil, r.Context().Err()
		}
		return response(`{"done":true,"message":{"role":"assistant","content":"noted"}}`), nil
	})
	job, first := delegate(t, a, `{"prompt":"work for a long time"}`)
	stranger := &conversation{Session: session.New(a.Session.Model), job: job}
	stranger.Session.Parent = session.ID()
	var record runner.Record
	runWorkspace(t, a, first, func(ctx context.Context, loop func(func() tea.Cmd)) (err error) {
		select {
		case <-asked:
		case <-ctx.Done():
			return ctx.Err()
		}
		if err = idle(ctx, a, loop); err != nil {
			return err
		}
		loop(func() tea.Cmd {
			id := ""
			for id = range a.background {
			}
			a.background[stranger.Session.ID] = stranger
			if named, err := a.resolveJob(a.Session.ID, stranger.Session.ID); err != nil || named != stranger.Session.ID {
				t.Errorf("a conversation another one started was adopted: %q %v", named, err)
			}
			delete(a.background, stranger.Session.ID)
			a.agentStopped, a.streamStopped = false, false
			return calls(a, "halt", `{"id":"`+id+`"}`)
		})
		record, err = finished(ctx, a, job)
		return err
	})
	if record.Status != "cancelled" || record.StopCause != "model" {
		t.Fatalf("the agent was not stopped through its conversation id: %+v", record)
	}
}

// TestConversationRunNeedsADelegatedToolCall fails a call from a tool that was not registered to outlive its turn.
func TestConversationRunNeedsADelegatedToolCall(t *testing.T) {
	a := pluginFixture(t, strings.Replace(agentTool, "background=true,", "", 1))
	a.Config.Execution.Mode = "manual"
	modelCalls(a, func(string) string { return "noted" })
	job, first := delegate(t, a, `{"prompt":"look around"}`)
	var record runner.Record
	runWorkspace(t, a, first, func(ctx context.Context, _ func(func() tea.Cmd)) (err error) {
		record, err = finished(ctx, a, job)
		return err
	})
	if record.Status != "failed" || !strings.Contains(record.Error, "background = true") || len(a.background) != 0 {
		t.Fatalf("a conversation ran for a tool call that cannot wait for it: %+v", record)
	}
}

// TestPromptForAWorkingConversationJoinsItsQueue answers the second tool call at once and leaves the report to the first.
// the notice is matched in the request body, where its quotes are escaped.
func TestPromptForAWorkingConversationJoinsItsQueue(t *testing.T) {
	a := pluginFixture(t, agentTool)
	a.Config.Execution.Mode = "manual"
	asked, release, told := make(chan struct{}, 4), make(chan struct{}), make(chan string, 8)
	a.Client.HTTP.Transport = transport(func(r *http.Request) (*http.Response, error) {
		body, _ := io.ReadAll(r.Body)
		if strings.Contains(string(body), "background command") {
			told <- string(body)
			return response(`{"done":true,"message":{"role":"assistant","content":"waiting"}}`), nil
		}
		asked <- struct{}{}
		select {
		case <-release:
		case <-r.Context().Done():
			return nil, r.Context().Err()
		}
		return response(`{"done":true,"message":{"role":"assistant","content":"done"}}`), nil
	})
	job, first := delegate(t, a, `{"prompt":"work for a long time","label":"scout"}`)
	var id, second, notice string
	var queued, report runner.Record
	runWorkspace(t, a, first, func(ctx context.Context, loop func(func() tea.Cmd)) (err error) {
		select {
		case <-asked:
		case <-ctx.Done():
			return ctx.Err()
		}
		if err = idle(ctx, a, loop); err != nil {
			return err
		}
		loop(func() (cmd tea.Cmd) {
			for id = range a.background {
			}
			second, cmd = delegate(t, a, `{"prompt":"one more thing","resume":"`+id+`"}`)
			return cmd
		})
		if queued, err = finished(ctx, a, second); err != nil {
			return err
		}
		close(release)
		if report, err = finished(ctx, a, job); err != nil {
			return err
		}
		for {
			select {
			case notice = <-told:
				if strings.Contains(notice, `agent \"scout\" replied`) {
					return nil
				}
			case <-ctx.Done():
				return ctx.Err()
			}
		}
	})
	saved, err := a.Store.Load(id)
	if err != nil || !strings.Contains(queued.Output, `queued for agent "scout"`) || !strings.HasSuffix(report.Output, "done\n") {
		t.Fatalf("the prompt was not queued for the working conversation: %q %q %v", queued.Output, report.Output, err)
	}
	if len(saved.Messages) != 4 || saved.Messages[2].Content != "one more thing" || saved.Label != "scout" {
		t.Fatalf("the queued prompt was not sent after the reply in flight: %+v", saved.Messages)
	}
	if want := "agent \"scout\" started\n┆ prompt: one more thing\nagent \"scout\" replied\n\ndone\n"; report.Output != want {
		t.Fatalf("the job's output does not tell the conversation's steps in order: %q", report.Output)
	}
	if strings.Contains(notice, "┆") || !strings.Contains(notice, "done") {
		t.Fatalf("the completion notice carries the steps or lost the report: %s", notice)
	}
}

// TestInterruptingPromptReplacesWhatAWorkingConversationIsDoing cuts off the reply in flight and sends the new prompt at once.
func TestInterruptingPromptReplacesWhatAWorkingConversationIsDoing(t *testing.T) {
	a := pluginFixture(t, agentTool)
	a.Config.Execution.Mode = "manual"
	asked := make(chan struct{}, 4)
	a.Client.HTTP.Transport = transport(func(r *http.Request) (*http.Response, error) {
		body, _ := io.ReadAll(r.Body)
		switch {
		case strings.Contains(string(body), "background command"):
			return response(`{"done":true,"message":{"role":"assistant","content":"waiting"}}`), nil
		case strings.Contains(string(body), "look at the other host"):
			return response(`{"done":true,"message":{"role":"assistant","content":"the other host is quiet"}}`), nil
		}
		asked <- struct{}{}
		<-r.Context().Done()
		return nil, r.Context().Err()
	})
	job, first := delegate(t, a, `{"prompt":"work for a long time","label":"scout"}`)
	var id, second string
	var answered, report runner.Record
	runWorkspace(t, a, first, func(ctx context.Context, loop func(func() tea.Cmd)) (err error) {
		select {
		case <-asked:
		case <-ctx.Done():
			return ctx.Err()
		}
		if err = idle(ctx, a, loop); err != nil {
			return err
		}
		loop(func() (cmd tea.Cmd) {
			for id = range a.background {
			}
			second, cmd = delegate(t, a, `{"prompt":"look at the other host","resume":"`+job+`","interrupt":true}`)
			return cmd
		})
		if answered, err = finished(ctx, a, second); err != nil {
			return err
		}
		report, err = finished(ctx, a, job)
		return err
	})
	saved, err := a.Store.Load(id)
	if err != nil || !strings.Contains(answered.Output, `agent "scout" was interrupted and given this prompt instead`) || !strings.HasSuffix(report.Output, "replied\n\nthe other host is quiet\n") {
		t.Fatalf("the working conversation was not redirected: %q %q %v", answered.Output, report.Output, err)
	}
	last := saved.Messages[len(saved.Messages)-2]
	if last.Content != "look at the other host" || saved.Messages[len(saved.Messages)-1].Content != "the other host is quiet" {
		t.Fatalf("the interrupting prompt was not what the conversation answered: %+v", saved.Messages)
	}
}

// TestPromptForAnotherConversationsAgentIsRefused keeps a conversation from steering an agent it did not start.
func TestPromptForAnotherConversationsAgentIsRefused(t *testing.T) {
	a := pluginFixture(t, agentTool)
	a.Config.Execution.Mode = "manual"
	modelCalls(a, func(string) string { return "noted" })
	stranger := &conversation{Session: session.New(a.Session.Model)}
	stranger.Session.Parent = session.ID()
	a.background = map[string]*conversation{stranger.Session.ID: stranger}
	job, first := delegate(t, a, `{"prompt":"do as I say","resume":"`+stranger.Session.ID+`"}`)
	var record runner.Record
	runWorkspace(t, a, first, func(ctx context.Context, _ func(func() tea.Cmd)) (err error) {
		record, err = finished(ctx, a, job)
		return err
	})
	if record.Status != "failed" || !strings.Contains(record.Error, "has no conversation") || len(stranger.queued) != 0 {
		t.Fatalf("a prompt reached an agent another conversation started: %+v %q", record, stranger.queued)
	}
}

// TestDelegatedPromptKeepsPrivateValuesAsReferences stores what the tool call said without the values it resolved.
func TestDelegatedPromptKeepsPrivateValuesAsReferences(t *testing.T) {
	a := pluginFixture(t, agentTool)
	a.Config.Execution.Mode = "manual"
	secret(t, a, "TOKEN=hunter2-value")
	modelCalls(a, func(string) string { return "noted" })
	job, first := delegate(t, a, `{"prompt":"log in with hunter2-value"}`)
	var record runner.Record
	runWorkspace(t, a, first, func(ctx context.Context, _ func(func() tea.Cmd)) (err error) {
		record, err = finished(ctx, a, job)
		return err
	})
	saved, err := a.Store.Load(started(t, a, record))
	if err != nil || len(saved.Messages) != 2 || !strings.HasPrefix(saved.Messages[0].Content, "log in with ") || strings.Contains(saved.Messages[0].Content, "hunter2-value") {
		t.Fatalf("the prompt was stored with a private value: %+v %v", saved.Messages, err)
	}
}

// TestAStepIsHiddenBeforeItIsShortened leaves no start of a private value at the end of a progress line.
func TestAStepIsHiddenBeforeItIsShortened(t *testing.T) {
	a := fixture(t)
	a.environmentCommand("set TARGET=long.private.example", false)
	said := ""
	a.progress = func(lines string) { said = lines }
	a.Session.Messages = []session.Message{{Role: "user", Content: strings.Repeat("x", 185) + " long.private.example"}}
	a.told = 0
	a.narrate()
	if !strings.HasPrefix(said, progressMark+"prompt: xxx") || strings.Contains(said, "lon") {
		t.Fatalf("got %q", said)
	}
}
