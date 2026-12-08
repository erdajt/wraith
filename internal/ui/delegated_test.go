package ui

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"strings"
	"testing"
	"time"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/erdajt/wraith/internal/ollama"
)

type workspaceProgram struct {
	transportProgram
	first tea.Cmd
}

func (p *workspaceProgram) Init() tea.Cmd {
	return tea.Batch(p.transportProgram.Init(), p.app.ticker(), p.first)
}

// runWorkspace runs the application loop with its ticks until work returns.
func runWorkspace(t *testing.T, a *App, first tea.Cmd, work func(context.Context) error) {
	t.Helper()
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	model := &workspaceProgram{first: first}
	model.app, model.work = a, func() error { return work(ctx) }
	program := tea.NewProgram(model, tea.WithContext(ctx), tea.WithInput(nil), tea.WithOutput(io.Discard), tea.WithoutRenderer(), tea.WithoutSignalHandler())
	if _, err := program.Run(); err != nil || model.err != nil {
		t.Fatalf("the workspace did not get there: %v %v", err, model.err)
	}
}

// modelCalls answers every model call through reply and hands what was sent to the test.
func modelCalls(a *App, reply func(all string) string) <-chan string {
	seen := make(chan string, 32)
	a.Client.HTTP.Transport = transport(func(r *http.Request) (*http.Response, error) {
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
	a.Config.Execution.Mode = "agent"
	seen := modelCalls(a, func(string) string { return "noted" })
	a.proposeExtension("survey", []byte(`{}`))
	if a.proposal == nil || a.proposal.timeout != delegatedTimeout {
		t.Fatalf("a background tool was not given a delegated task's time: %q", a.notice)
	}
	id := a.proposal.launch.ID
	first := a.approvalAction("run")
	if n := len(a.Session.Messages); n == 0 || a.Session.Messages[n-1].Evidence == nil || a.Session.Messages[n-1].Evidence.Kind != "started" {
		t.Fatal("the model was not given a receipt at once")
	}

	runWorkspace(t, a, first, func(ctx context.Context) error { return sent(ctx, seen, "nothing found") })
	record, err := a.history().Load(id)
	if err != nil || !record.Delegated || !record.Detached || record.Output != "all quiet\nnothing found\n" {
		t.Fatalf("the report was not kept as plain text: %+v %v", record, err)
	}
}
