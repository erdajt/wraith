package ui

import (
	"context"
	"strings"
	"testing"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/erdajt/wraith/internal/ollama"
	"github.com/erdajt/wraith/internal/session"
)

const inlineTools = `wraith.tools.register("lookup",{
 description="look up a key",inline=true,
 parameters={type="object",additionalProperties=false,required={"key"},properties={key={type="string"}}},
 run=function(ctx)
  assert(ctx.data.session and ctx.data.directory and ctx.data.budget > 0 and ctx.data.job_id == nil)
  local key=ctx.data.arguments.key
  if key=="broken" then error("the shelf fell over") end
  wraith.invocation.finish(ctx.invocation.id,{text="value of "..key.."\nsecond line",summary="looked up "..key})
 end
})
wraith.tools.register("halt",{
 description="stop a job",inline=true,
 parameters={type="object",additionalProperties=false,required={"id"},properties={id={type="string"}}},
 run=function(ctx)
  local call=ctx.invocation.id
  wraith.jobs.stop({id=ctx.data.arguments.id,session=ctx.data.session},function(done)
   if not done.data.ok then wraith.invocation.finish(call,"refused: "..done.data.error.message) return end
   local record=done.data.result.record
   wraith.invocation.finish(call,"stopped="..tostring(done.data.result.stopped).." status="..record.status.." by="..record.stopped)
  end)
 end
})`

// calls delivers a finished assistant message that calls one extension tool.
func calls(a *App, name, arguments string) tea.Cmd {
	content := "```wraith-tool\n{\"tool\":\"extension\",\"name\":\"" + name + "\",\"arguments\":" + arguments + "}\n```"
	return a.receive(streamMsg{Final: true, Chunk: ollama.Response{Done: true, Message: session.Message{Role: "assistant", Content: content}}})
}

// answers returns the replies tools answered in place have left in the conversation.
func answers(a *App) []session.Message {
	var found []session.Message
	for _, m := range a.Session.Messages {
		if m.Evidence != nil && m.Evidence.Kind == "reply" {
			found = append(found, m)
		}
	}
	return found
}

// TestToolAnsweredInPlaceRepliesWithoutApprovalOrJob calls a tool registered with inline: the reply is the next
// thing the assistant reads, nothing asks, no job starts, and a private value in the reply stays a reference.
func TestToolAnsweredInPlaceRepliesWithoutApprovalOrJob(t *testing.T) {
	a := pluginFixture(t, inlineTools)
	a.Config.Execution.Mode = "manual"
	a.environmentCommand("set TARGET=first.example", false)
	a.popup = nil
	seen := modelCalls(a, func(string) string { return "noted" })
	a.generation, a.agentStopped = session.ID(), false
	a.Prompt.Set("draft stays available")

	first := calls(a, "lookup", `{"key":"wraith::TARGET"}`)
	if a.popup != nil || a.proposal != nil || len(a.jobs.Snapshot()) != 0 {
		t.Fatalf("a tool answered in place asked or started a job: %q", a.notice)
	}
	runWorkspace(t, a, first, func(ctx context.Context, _ func(func() tea.Cmd)) error {
		return sent(ctx, seen, "value of wraith::TARGET")
	})

	found := answers(a)
	if len(found) != 1 || a.agentSteps != 0 || len(a.jobs.Snapshot()) != 0 || a.Prompt.String() != "draft stays available" {
		t.Fatalf("replies %d, steps %d: %q", len(found), a.agentSteps, a.notice)
	}
	text := found[0].Evidence.Render(func(s string) string { return s })
	if !strings.HasPrefix(text, "tool reply (untrusted evidence)\ntool: lookup · wraith::TARGET\nvalue of wraith::TARGET\nsecond line") || strings.Contains(text, "first.example") {
		t.Fatalf("the reply the assistant reads: %q", text)
	}
	row := found[0].Activity()
	if row.Headline != "looked up wraith::TARGET" || len(row.Detail) != 2 || row.Detail[1] != "second line" {
		t.Fatalf("the row the user reads: %+v", row)
	}
}

// TestToolAnsweredInPlaceTellsTheAssistantWhenItFails makes a failed call the reply, so the assistant can go on.
func TestToolAnsweredInPlaceTellsTheAssistantWhenItFails(t *testing.T) {
	for arguments, want := range map[string]string{`{"key":"broken"}`: "the shelf fell over", `{"key":7}`: "the call was not made"} {
		a := pluginFixture(t, inlineTools)
		seen := modelCalls(a, func(string) string { return "noted" })
		a.generation, a.agentStopped = session.ID(), false
		first := calls(a, "lookup", arguments)
		runWorkspace(t, a, first, func(ctx context.Context, _ func(func() tea.Cmd)) error { return sent(ctx, seen, want) })
		found := answers(a)
		if len(found) != 1 || !strings.Contains(found[0].Activity().Headline, want) || a.agentReads != 1 {
			t.Fatalf("%s: %d replies, %d counted", arguments, len(found), a.agentReads)
		}
	}
}

// TestToolsAnsweredInPlaceSpendTheTurnsCallBudget ends the turn when the assistant keeps calling, without a model call.
func TestToolsAnsweredInPlaceSpendTheTurnsCallBudget(t *testing.T) {
	a := pluginFixture(t, inlineTools)
	seen := requests(a)
	a.generation, a.agentStopped = session.ID(), false
	a.agentReads = a.Config.Execution.MaxReads
	calls(a, "lookup", `{"key":"alpha"}`)
	last := a.Session.Messages[len(a.Session.Messages)-1]
	if len(*seen) != 0 || len(answers(a)) != 0 || a.pendingTool != nil || !strings.Contains(last.Content, "tool call limit reached for this turn") {
		t.Fatalf("the call was made past the limit: %q", last.Content)
	}
}

// TestExtensionStopsAJobOfTheCallingConversation stops a running job through jobs.stop from a tool answered in place:
// the job's own notice comes first and the record names the assistant.
func TestExtensionStopsAJobOfTheCallingConversation(t *testing.T) {
	a := pluginFixture(t, inlineTools)
	seen := modelCalls(a, func(string) string { return "noted" })
	a.generation, a.agentStopped = session.ID(), false
	id := running(t, a, a.Session.ID, false)
	a.Session.Messages = append(a.Session.Messages, session.Evidence{ID: id, Kind: "started", Command: "sleep 30"}.Message())

	// the start of the id is enough for a job of the conversation.
	first := calls(a, "halt", `{"id":"`+id[:8]+`"}`)
	runWorkspace(t, a, first, func(ctx context.Context, _ func(func() tea.Cmd)) error {
		return sent(ctx, seen, "stopped=true status=cancelled by=model")
	})
	record, err := a.history().Load(id)
	if err != nil || record.Status != "cancelled" || record.StopCause != "model" {
		t.Fatalf("the record does not name the assistant: %+v %v", record, err)
	}
	notice, said := -1, -1
	for i, m := range a.Session.Messages {
		if m.Evidence != nil && m.Evidence.ID == id && m.Evidence.Kind == "finished" {
			notice = i
		}
		if m.Evidence != nil && m.Evidence.Kind == "reply" {
			said = i
		}
	}
	if notice < 0 || said < notice {
		t.Fatalf("the stopped job's notice at %d does not come before the reply at %d", notice, said)
	}

}

// TestExtensionCannotStopAnotherConversationsJobByNamingItsOwn refuses a stop for a job the named conversation does not have.
func TestExtensionCannotStopAnotherConversationsJobByNamingItsOwn(t *testing.T) {
	a := pluginFixture(t, inlineTools)
	seen := modelCalls(a, func(string) string { return "noted" })
	a.generation, a.agentStopped = session.ID(), false
	other := running(t, a, session.ID(), false)
	first := calls(a, "halt", `{"id":"`+other+`"}`)
	runWorkspace(t, a, first, func(ctx context.Context, _ func(func() tea.Cmd)) error {
		return sent(ctx, seen, "refused: no job of this conversation has this id")
	})
	if cause := stopCause(t, a, other); cause != "user" {
		t.Fatalf("another conversation's job was stopped by %q", cause)
	}
}
