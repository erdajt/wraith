package ui

import (
	"context"
	"encoding/json"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/erdajt/wraith/internal/ollama"
	"github.com/erdajt/wraith/internal/plugin"
	"github.com/erdajt/wraith/internal/runner"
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
})
wraith.tools.register("pad",{
 description="fill the reply to its last byte",inline=true,
 parameters={type="object",additionalProperties=false,required={"tail"},properties={tail={type="string"}}},
 run=function(ctx)
  local tail=ctx.data.arguments.tail
  wraith.invocation.finish(ctx.invocation.id,{text=string.rep("x",ctx.data.budget-6)..tail.." after",summary=string.rep("s",194)..tail})
 end
})
wraith.tools.register("peek",{
 description="read a job",inline=true,
 parameters={type="object",additionalProperties=false,required={"id"},properties={id={type="string"},session={type="string"},pattern={type="string"},regex={type="boolean"}}},
 run=function(ctx)
  local call,args=ctx.invocation.id,ctx.data.arguments
  wraith.jobs.output({id=args.id,session=args.session,pattern=args.pattern,regex=args.regex},function(done)
   if not done.data.ok then wraith.invocation.finish(call,"refused "..done.data.error.code..": "..done.data.error.message) return end
   local result,lines=done.data.result,{}
   for _,line in ipairs(result.page.lines) do lines[#lines+1]=line.text end
   local raw=(result.record.command..result.record.label..table.concat(lines)):find("first.example",1,true)~=nil
   wraith.invocation.finish(call,"matched="..result.page.stats.matched_lines.." raw="..tostring(raw).." label="..result.record.label.." lines="..table.concat(lines,"|"))
  end)
 end
})
wraith.tools.register("hold",{description="never answers",inline=true,parameters={type="object"},run=function() end})`

// running starts a tracked job outside any agent turn and returns its id.
func running(t *testing.T, a *App, owner string, hidden bool) string {
	t.Helper()
	record := runner.Record{ID: session.ID(), Session: owner, Shell: "/bin/sh", Command: "sleep 30", Agent: true, ShareOutput: !hidden, OutputHidden: hidden, Background: true, Detached: true}
	if err := a.jobs.Start(context.Background(), record, time.Minute); err != nil {
		t.Fatal(err)
	}
	return record.ID
}

// stopCause ends a job as the user and reports who its record says stopped it first.
func stopCause(t *testing.T, a *App, id string) string {
	t.Helper()
	a.jobs.Stop(id, "user")
	a.jobs.Close()
	record, err := a.history().Load(id)
	if err != nil {
		t.Fatal(err)
	}
	return record.StopCause
}

// calls delivers a finished assistant message that calls one extension tool.
func calls(a *App, name, arguments string) tea.Cmd {
	content := "```wraith-tool\n{\"tool\":\"extension\",\"name\":\"" + name + "\",\"arguments\":" + arguments + "}\n```"
	return a.receive(streamMsg{Serial: a.streamSerial, Final: true, Chunk: said(content)})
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
	a.environmentCommand("set TARGET=first.example", false)
	a.popup = nil
	seen := modelCalls(a, func(string) string { return "noted" })
	a.generation, a.agentStopped = session.ID(), false
	a.Prompt.Set("draft stays available")

	first := calls(a, "lookup", `{"key":"wraith::TARGET"}`)
	if a.popup != nil || len(a.jobs.Snapshot()) != 0 {
		t.Fatalf("a tool answered in place asked or started a job: %q", a.notice)
	}
	runWorkspace(t, a, first, func(ctx context.Context, _ func(func() tea.Cmd)) error {
		return sent(ctx, seen, "value of wraith::TARGET")
	})

	found := answers(a)
	if len(found) != 1 || a.toolCalls != 1 || len(a.jobs.Snapshot()) != 0 || a.Prompt.String() != "draft stays available" {
		t.Fatalf("%d replies, %d counted: %q", len(found), a.toolCalls, a.notice)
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
		if len(found) != 1 || !strings.Contains(found[0].Activity().Headline, want) || a.toolCalls != 1 {
			t.Fatalf("%s: %d replies, %d counted", arguments, len(found), a.toolCalls)
		}
	}
}

// TestToolsAnsweredInPlaceSpendTheTurnsCallBudget ends the turn when the assistant keeps calling, without a model
// call and without stopping it for good: a later completion still wakes the model, with a fresh budget.
func TestToolsAnsweredInPlaceSpendTheTurnsCallBudget(t *testing.T) {
	a := pluginFixture(t, inlineTools)
	seen := requests(a)
	a.generation, a.agentStopped = session.ID(), false
	a.toolCalls = a.Config.Execution.ToolCalls
	calls(a, "lookup", `{"key":"alpha"}`)
	last := a.Session.Messages[len(a.Session.Messages)-1]
	if len(*seen) != 0 || len(answers(a)) != 0 || a.taken() != nil || a.agentStopped || a.busy || !strings.Contains(last.Content, "this turn has made its 150 tool calls") || !strings.Contains(a.notice, "tool call limit") {
		t.Fatalf("the call was made past the limit, or the turn was stopped for good: %q", last.Content)
	}

	id := session.ID()
	a.Session.Messages = append(a.Session.Messages, session.Evidence{ID: id, Kind: "started", Command: "make"}.Message())
	a.pendingRuns[id] = runner.Record{ID: id, Session: a.Session.ID, Agent: true, ShareOutput: true, Command: "make", Status: "completed", Finished: time.Now()}
	a.deliver()
	drain(t, a)
	if len(*seen) != 1 || a.toolCalls != 0 {
		t.Fatalf("a later completion did not wake the model with a fresh budget: %d calls, %d counted", len(*seen), a.toolCalls)
	}
}

// held makes a call that its tool never answers, so the test decides what happens while it is out.
func held(t *testing.T) *App {
	t.Helper()
	a := pluginFixture(t, inlineTools)
	a.generation, a.agentStopped = session.ID(), false
	calls(a, "hold", `{}`)
	if a.made() == nil || a.taken() == nil || a.busy {
		t.Fatalf("the call was not made, or it took the conversation: %q", a.notice)
	}
	return a
}

// answer is the reply a call's tool would have given.
func answer(call *toolCall, text string) toolReplyMsg {
	return toolReplyMsg{call: call, evidence: &session.Evidence{Kind: "reply", Tool: call.request.Name, Command: call.request.Name + " {}", Output: text}}
}

// TestToolReplyWaitsForASelectionAndLeavesADraftAlone keeps a reply out of the conversation while the user selects
// text, and stores it, once, before the model is called.
func TestToolReplyWaitsForASelectionAndLeavesADraftAlone(t *testing.T) {
	a := held(t)
	call := a.made()
	a.Prompt.Set("keep this draft")
	a.visualMode = "visual"
	a.Update(answer(call, "the answer"))
	if a.Prompt.String() != "keep this draft" || a.made() == nil || len(answers(a)) != 0 {
		t.Fatal("a reply disturbed a selection or was stored during it")
	}
	a.Client.HTTP.Transport = transport(func(*http.Request) (*http.Response, error) {
		saved, err := a.Store.Load(a.Session.ID)
		if err != nil || len(saved.Messages) != 2 || saved.Messages[1].Evidence == nil {
			t.Error("the model was called before the reply was saved")
		}
		return response(`{"done":true,"message":{"role":"assistant","content":"received"}}`), nil
	})
	a.visualMode = ""
	a.runCall()
	drain(t, a)
	if a.toolCalls != 1 || len(answers(a)) != 1 || a.made() != nil || a.Prompt.String() != "keep this draft" {
		t.Fatal("the held reply was lost or stored twice, or the draft changed")
	}
}

// TestToolReplyOfAnotherTurnIsDropped discards a call, and a reply that still arrives, across every change of owner. a
// stop says once that the call was made. a change of mode is none: tools are called in every mode that takes requests.
func TestToolReplyOfAnotherTurnIsDropped(t *testing.T) {
	for _, change := range []string{"stop", "session", "turn", "request", "close"} {
		t.Run(change, func(t *testing.T) {
			a := held(t)
			call, before := a.made(), len(a.Session.Messages)
			switch change {
			case "stop":
				a.stopAgent("user")
				if m := a.Session.Messages; len(m) != before+1 || !strings.Contains(m[before].Content, "its reply was not kept: the turn was stopped first") {
					t.Fatalf("the stopped call has no answer: %+v", m)
				}
				before++
			case "session":
				a.Session.ID = session.ID()
			case "turn":
				a.generation = session.ID()
			case "request":
				a.passCall()
			case "close":
				a.Close()
			}
			a.reconcileCall()
			if a.made() != nil {
				t.Fatal("a call outlived the turn that made it")
			}
			if change != "close" {
				a.Update(answer(call, "too late"))
			}
			if len(a.Session.Messages) != before || a.toolCalls != 0 {
				t.Fatal("a reply for another turn reached the conversation")
			}
		})
	}
}

// TestToolCallIsMadeAgainWhenPrivateValuesChange drops a reply resolved with an old snapshot and calls again.
func TestToolCallIsMadeAgainWhenPrivateValuesChange(t *testing.T) {
	a := held(t)
	old := a.made()
	a.environmentCommand("set TARGET=private.example", false)
	a.popup = nil
	a.Update(answer(old, "private.example is up"))
	if a.made() != nil || a.taken() == nil || len(answers(a)) != 0 {
		t.Fatal("a reply resolved with old private values was stored")
	}
	a.runCall()
	if a.made() == nil || a.made() == old {
		t.Fatalf("the call was not made again: %q", a.notice)
	}
	requests(a)
	a.Update(answer(a.made(), "private.example is up"))
	drain(t, a)
	if found := answers(a); len(found) != 1 || found[0].Evidence.Output != "wraith::TARGET is up" {
		t.Fatalf("the reply kept a private value: %+v", found)
	}
}

// TestFailedReplySaveLeavesTheConversationUnchanged ends the turn when the reply cannot be saved.
func TestFailedReplySaveLeavesTheConversationUnchanged(t *testing.T) {
	a := held(t)
	before := len(a.Session.Messages)
	path := filepath.Join(t.TempDir(), "blocked")
	if err := os.WriteFile(path, nil, 0600); err != nil {
		t.Fatal(err)
	}
	a.Store.Root = path
	a.Update(answer(a.made(), "the answer"))
	if len(a.Session.Messages) != before || a.toolCalls != 0 || !a.agentStopped || a.taken() != nil {
		t.Fatal("a reply that could not be saved was kept")
	}
}

// TestToolCallWaitsForRoomInTheContext asks to compact before a call whose reply would not fit, and makes no call
// but says so when the user declines.
func TestToolCallWaitsForRoomInTheContext(t *testing.T) {
	a := pluginFixture(t, inlineTools)
	a.generation, a.agentStopped = session.ID(), false
	a.Session.Messages = []session.Message{{Role: "user", Content: strings.Repeat("long context ", 3000)}}
	a.queueCalls([]session.Call{{Name: "lookup", Arguments: []byte(`{"key":"alpha"}`)}})
	a.pendingPrompt = "a prompt whose compaction could not start"
	a.runCall()
	if a.popup == nil || a.popup.Kind != "overflow" || a.taken() == nil || a.made() != nil || a.toolCalls != 0 || len(a.Session.Messages) != 1 {
		t.Fatal("the call was made before compaction")
	}
	a.menuKey(key("n"))
	if a.taken() != nil || a.made() != nil || a.toolCalls != 0 || len(a.Session.Messages) != 2 || !strings.Contains(a.Session.Messages[1].Content, "the last request was not run: the user declined to compact") {
		t.Fatalf("a declined compaction made the call or left it unanswered: %+v", a.Session.Messages[1:])
	}
}

// TestFailedCompactionDropsThePendingToolCall ends the turn instead of trying the call on every tick.
func TestFailedCompactionDropsThePendingToolCall(t *testing.T) {
	a := pluginFixture(t, inlineTools)
	a.agentStopped = false
	a.queueCalls([]session.Call{{Name: "lookup", Arguments: []byte(`{"key":"alpha"}`)}})
	a.finishCompact(compactMsg{Err: context.Canceled})
	if a.taken() != nil || !a.agentStopped || a.toolCalls != 0 {
		t.Fatal("a failed compaction kept the call")
	}
}

// TestLargeContextLeavesRoomForAToolReply makes the call in a context far larger than any reply.
func TestLargeContextLeavesRoomForAToolReply(t *testing.T) {
	a := pluginFixture(t, inlineTools)
	a.Config = a.Config.WithModelContext(a.Session.Model, int(^uint(0)>>1)/2)
	a.generation, a.agentStopped = session.ID(), false
	calls(a, "hold", `{}`)
	if a.made() == nil || a.popup != nil {
		t.Fatal("a large context was taken for a full one")
	}
}

// TestToolReplyCarriesEveryPendingNotice proves a model call never starts with a finished command left unsaid.
func TestToolReplyCarriesEveryPendingNotice(t *testing.T) {
	a := held(t)
	finished := runner.Record{ID: session.ID(), Session: a.Session.ID, Agent: true, ShareOutput: true, Command: "make", Status: "cancelled", StopCause: "user", Finished: time.Now()}
	receipt := session.Evidence{ID: finished.ID, Kind: "started", Command: "make"}.Message()
	a.Session.Messages = slices.Insert(a.Session.Messages, len(a.Session.Messages)-1, receipt)
	a.pendingRuns[finished.ID] = finished
	made := 0
	a.Client.HTTP.Transport = transport(func(r *http.Request) (*http.Response, error) {
		var body ollama.Request
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
			return nil, err
		}
		made++
		n := len(body.Messages)
		if n < 3 || !strings.Contains(body.Messages[n-2].Content, "stopped by the user") || !strings.Contains(body.Messages[n-1].Content, "the answer") {
			t.Errorf("request left a finished command unsaid: %+v", body.Messages)
		}
		return response(`{"done":true,"message":{"role":"assistant","content":"noted"}}`), nil
	})
	a.Update(answer(a.made(), "the answer"))
	drain(t, a)
	if made != 1 || len(a.pendingRuns) != 0 {
		t.Fatalf("pending notice did not travel with the tool reply: %d calls", made)
	}
	var named []string
	for _, m := range a.Session.Messages {
		if m.Notice() && m.Call != nil {
			named = append(named, m.Content)
		}
	}
	if len(named) != 1 || !strings.Contains(named[0], "the answer") {
		t.Fatalf("a finished job was saved as the result of the call: %q", named)
	}
}

// TestNoticesAreStoredWhileAToolReplyIsHeldBack keeps a finished command visible even though the reply cannot be sent
// yet.
func TestNoticesAreStoredWhileAToolReplyIsHeldBack(t *testing.T) {
	a := held(t)
	seen := requests(a)
	before := len(a.Session.Messages)
	r := runner.Record{ID: session.ID(), Session: a.Session.ID, Generation: a.generation, Agent: true, ShareOutput: true, Command: "id", Status: "completed", Output: "uid=1000\n", Finished: time.Now()}
	a.pendingRuns[r.ID] = r
	a.Prompt.Set("still typing")
	a.held = &question{label: "compaction", open: func() tea.Cmd { return nil }}
	a.syncJobs()
	if len(a.Session.Messages) != before+1 || !strings.Contains(a.Session.Messages[before].Content, "uid=1000") || a.taken() == nil || len(*seen) != 0 || a.Prompt.String() != "still typing" {
		t.Fatalf("notice waited behind the tool reply, or the draft was disturbed: %d messages", len(a.Session.Messages))
	}
}

// TestToolCallActsAtOnceAndRepliesWhenTheWorkspaceIsFree stops a job through a tool answered in place while a
// selection holds the reply back.
func TestToolCallActsAtOnceAndRepliesWhenTheWorkspaceIsFree(t *testing.T) {
	a := pluginFixture(t, inlineTools)
	seen := modelCalls(a, func(string) string { return "noted" })
	a.generation, a.agentStopped = session.ID(), false
	id := running(t, a, a.Session.ID, false)
	a.Session.Messages = append(a.Session.Messages, session.Evidence{ID: id, Kind: "started", Command: "sleep 30"}.Message())
	a.visualMode = "visual"
	first := calls(a, "halt", `{"id":"`+id+`"}`)
	runWorkspace(t, a, first, func(ctx context.Context, loop func(func() tea.Cmd)) error {
		if _, err := finished(ctx, a, id); err != nil {
			return err
		}
		if err := settled(ctx, loop, func() bool { return a.made() != nil && a.made().result != nil }); err != nil {
			return err
		}
		loop(func() tea.Cmd {
			if len(answers(a)) != 0 || len(seen) != 0 {
				t.Error("the reply did not wait for the selection")
			}
			a.visualMode = ""
			return nil
		})
		return sent(ctx, seen, "stopped=true status=cancelled by=model")
	})
}

// TestExtensionStopsAJobOfTheCallingConversation stops a running job through jobs.stop from a tool answered in place:
// the job's own notice comes first and the record names the assistant.
func TestExtensionStopsAJobOfTheCallingConversation(t *testing.T) {
	a := pluginFixture(t, inlineTools)
	seen := modelCalls(a, func(string) string { return "noted" })
	a.generation, a.agentStopped = session.ID(), false
	id := running(t, a, a.Session.ID, false)
	a.Session.Messages = append(a.Session.Messages, session.Evidence{ID: id, Kind: "started", Command: "sleep 30"}.Message())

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

// TestExtensionCannotStopAnotherConversationsJobByNamingItsOwn refuses a stop for a job the named conversation does not
// have.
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

// TestToolReplyIsRedactedBeforeItIsCut leaves no part of a private value where a cut falls inside it, in the
// reply or in the line that names it.
func TestToolReplyIsRedactedBeforeItIsCut(t *testing.T) {
	a := pluginFixture(t, inlineTools)
	a.environmentCommand("set TARGET=first.example", false)
	a.popup = nil
	seen := modelCalls(a, func(string) string { return "noted" })
	a.generation, a.agentStopped = session.ID(), false
	first := calls(a, "pad", `{"tail":"wraith::TARGET"}`)
	runWorkspace(t, a, first, func(ctx context.Context, _ func(func() tea.Cmd)) error { return sent(ctx, seen, "reply cut") })
	found := answers(a)
	if len(found) != 1 {
		t.Fatalf("%d replies: %q", len(found), a.notice)
	}
	e := found[0].Evidence
	if strings.Contains(e.Output, "first") || strings.Contains(e.Title, "first") || !strings.HasSuffix(e.Output, "xwraith"+replyCut) || !strings.HasSuffix(e.Title, "swrait…") {
		t.Fatalf("a cut left part of a private value: title %q, end of reply %q", e.Title, e.Output[max(0, len(e.Output)-90):])
	}
}

// TestQueriesInsideAToolCallReadWhatTheAssistantMayRead holds a tool answered in place to what the assistant may
// read, whatever the tool asks for: a search matches the lines as the assistant is shown them, so it cannot test
// a guess at a private value, output the user withheld is refused, and so is another conversation's job.
func TestQueriesInsideAToolCallReadWhatTheAssistantMayRead(t *testing.T) {
	a := pluginFixture(t, inlineTools)
	a.environmentCommand("conversation set TARGET=first.example", false)
	a.popup = nil
	modelCalls(a, func(string) string { return "noted" })
	elsewhere := session.ID()
	start := func(owner string, hidden bool) string {
		record := runner.Record{ID: session.ID(), Session: owner, Shell: "/bin/sh", Command: "echo host first.example is up", Agent: true, ShareOutput: !hidden, OutputHidden: hidden, Background: true, Detached: true, CaptureLimit: 1 << 20, TailLimit: 64 << 10}
		if err := a.jobs.Start(context.Background(), record, time.Minute); err != nil {
			t.Fatal(err)
		}
		return record.ID
	}
	shared, hidden, other := start(a.Session.ID, false), start(a.Session.ID, true), start(elsewhere, false)
	a.environmentCommand("conversation unset TARGET", false)
	if _, err := a.Variables.Validate("wraith::TARGET", true); err == nil {
		t.Fatal("original binding is still active during the assistant queries")
	}
	a.popup = nil

	replies := map[string]string{}
	runWorkspace(t, a, nil, func(ctx context.Context, loop func(func() tea.Cmd)) error {
		for _, id := range []string{shared, hidden, other} {
			if _, err := finished(ctx, a, id); err != nil {
				return err
			}
		}
		for name, arguments := range map[string]string{
			"guess":     `{"id":"` + shared + `","pattern":"host fir"}`,
			"class":     `{"id":"` + shared + `","pattern":"host f[a-m]","regex":true}`,
			"reference": `{"id":"` + shared + `","pattern":"is up"}`,
			"hidden":    `{"id":"` + hidden + `"}`,
			"other":     `{"id":"` + other + `","session":"` + elsewhere + `"}`,
		} {
			text, _, err := asked(ctx, loop, a, "peek", arguments)
			if err != nil {
				return err
			}
			replies[name] = text
		}
		return nil
	})
	for name, want := range map[string]string{
		"guess":     "matched=0 raw=false",
		"class":     "matched=0 raw=false",
		"reference": "matched=1 raw=false label=echo host wraith::TARGET is up lines=host wraith::TARGET is up",
		"hidden":    "refused withheld: output withheld by user",
		"other":     "refused not_found: no job of this conversation has this id",
	} {
		if !strings.Contains(replies[name], want) {
			t.Errorf("%s: %q, want %q", name, replies[name], want)
		}
	}
}

// TestReplyWithoutRoomWaitsForCompactionAndTheCallIsNotMadeAgain keeps the reply of a call that was made while
// the context is compacted to hold it: what the tool did is done once, and its own account of it is what is stored.
func TestReplyWithoutRoomWaitsForCompactionAndTheCallIsNotMadeAgain(t *testing.T) {
	a := held(t)
	call := a.made()
	a.Session.Messages = append(a.Session.Messages, session.Message{Role: "notice", Content: strings.Repeat("long context ", 3000)})
	a.Update(answer(call, "the answer"))
	a.runCall()
	if a.popup == nil || a.popup.Kind != "overflow" || a.made() != call || call.result == nil || a.taken() == nil || a.toolCalls != 0 || len(answers(a)) != 0 {
		t.Fatalf("the reply was not held for compaction: popup %+v, call kept %v", a.popup, a.made() == call)
	}
	if !strings.Contains(a.popup.Items[2].Detail, "the call was made") {
		t.Fatalf("declining is described as %q", a.popup.Items[2].Detail)
	}

	a.popup = nil
	a.Session.Messages = a.Session.Messages[:len(a.Session.Messages)-1]
	a.runCall()
	if found := answers(a); len(found) != 1 || found[0].Evidence.Output != "the answer" || a.toolCalls != 1 || a.made() != nil || a.taken() != nil {
		t.Fatalf("the held reply was not stored once there was room: %d replies, %d counted", len(found), a.toolCalls)
	}
}

// TestDecliningCompactionTellsTheAssistantTheCallWasMade does not leave the assistant to think nothing happened.
func TestDecliningCompactionTellsTheAssistantTheCallWasMade(t *testing.T) {
	a := held(t)
	a.Session.Messages = append(a.Session.Messages, session.Message{Role: "notice", Content: strings.Repeat("long context ", 3000)})
	a.Update(answer(a.made(), "the answer"))
	a.menuKey(key("n"))
	last := a.Session.Messages[len(a.Session.Messages)-1]
	if a.made() != nil || a.taken() != nil || len(answers(a)) != 0 || !last.Notice() || !strings.Contains(last.Content, "was made, but its reply was not kept") {
		t.Fatalf("after declining: %q", last.Content)
	}
}

// TestReplyThatStillDoesNotFitAfterCompactionIsShortened stores what fits and says that the rest was cut.
func TestReplyThatStillDoesNotFitAfterCompactionIsShortened(t *testing.T) {
	a := held(t)
	a.made().compacted, a.made().budget = true, 1<<20
	a.Update(answer(a.made(), strings.Repeat("a line of output\n", 6000)))
	found := answers(a)
	if len(found) != 1 || a.toolCalls != 1 || a.popup != nil || !strings.HasSuffix(found[0].Evidence.Output, replyCut) || len(found[0].Evidence.Output) < 256 {
		t.Fatalf("%d replies, popup %+v: %q", len(found), a.popup, a.notice)
	}
}

// TestPromptSentWhileACallIsOutSaysTheCallWasMade tells the assistant the truth about a call the prompt overtook.
func TestPromptSentWhileACallIsOutSaysTheCallWasMade(t *testing.T) {
	a := held(t)
	a.Prompt.Set("something else")
	a.submit()
	admitted(t, a, a.conversation)
	said := false
	for _, m := range a.Session.Messages {
		if m.Notice() && strings.Contains(m.Content, "request was not run") {
			t.Fatalf("the assistant is told the call was not made: %q", m.Content)
		}
		said = said || m.Notice() && strings.Contains(m.Content, "the last tool call was made, but its reply was not kept")
	}
	if !said || a.taken() != nil {
		t.Fatalf("the overtaken call was not accounted for: %q", a.notice)
	}
}

// TestTheTurnWaitsAfterACall that needs no answer, unless another call of the same reply has something to say. a prompt
// goes on, and the assistant reads the reply then.
func TestTheTurnWaitsAfterACall(t *testing.T) {
	const rests = inlineTools + `
wraith.tools.register("ring", {
 description = "ring", inline = true, parameters = { type = "object", properties = { how = { type = "string" } } },
 run = function(ctx) wraith.invocation.finish(ctx.invocation.id, { text = "rang " .. tostring(ctx.data.rest), rest = ctx.data.arguments.how == "rest" }) end,
})
wraith.gates.add("calm", function(ctx)
 local how = ctx.data.arguments.how
 wraith.invocation.finish(ctx.invocation.id, { decision = how == "no" and "deny" or "allow", text = "refused", rest = how == "gate" })
end)`
	for name, c := range map[string]struct {
		calls  []string
		replys int
	}{
		"one":              {[]string{`ring {"how":"rest"}`}, 0},
		"by the gate":      {[]string{`ring {"how":"gate"}`}, 0},
		"two":              {[]string{`ring {"how":"rest"}`, `ring {"how":"gate"}`}, 0},
		"another before":   {[]string{`lookup {"key":"alpha"}`, `ring {"how":"rest"}`}, 1},
		"another after":    {[]string{`ring {"how":"rest"}`, `lookup {"key":"alpha"}`}, 1},
		"a failure before": {[]string{`lookup {"key":"broken"}`, `ring {"how":"rest"}`}, 1},
		"a refusal before": {[]string{`ring {"how":"no"}`, `ring {"how":"rest"}`}, 1},
	} {
		t.Run(name, func(t *testing.T) {
			a := pluginFixture(t, rests)
			seen := modelCalls(a, func(string) string { return "noted" })
			a.generation, a.agentStopped = session.ID(), false
			answer := said("looking")
			for _, call := range c.calls {
				tool, arguments, _ := strings.Cut(call, " ")
				answer.Calls = append(answer.Calls, session.Call{Name: tool, Arguments: json.RawMessage(arguments)})
			}
			answered := func() (n int) {
				for _, m := range a.Session.Messages {
					if m.Role != "assistant" && m.Call != nil {
						n++
					}
				}
				return n
			}
			runWorkspace(t, a, a.receive(streamMsg{Serial: a.streamSerial, Final: true, Chunk: answer}), func(ctx context.Context, loop func(func() tea.Cmd)) error {
				if err := settled(ctx, loop, func() bool { return answered() == len(c.calls) && !a.busy && len(seen) == c.replys }); err != nil {
					return err
				}
				for range 5 {
					loop(func() tea.Cmd { return a.advance() })
				}
				loop(func() tea.Cmd {
					if a.agentStopped || a.busy || a.owed() || len(seen) != c.replys {
						t.Errorf("stopped %t, busy %t, owed %t, %d model calls", a.agentStopped, a.busy, a.owed(), len(seen))
					}
					return prompt(a, "go on")()
				})
				return settled(ctx, loop, func() bool { return !a.busy && len(seen) == c.replys+1 })
			})
			all := ""
			for range c.replys + 1 {
				all = <-seen
			}
			if !strings.Contains(all, "go on") || strings.Contains(strings.Join(c.calls, ""), "gate") && !strings.Contains(all, "rang true") {
				t.Fatalf("the model is sent %s", all)
			}
		})
	}
}

// TestAChangedCallHasNoSubject because the assistant named another one.
func TestAChangedCallHasNoSubject(t *testing.T) {
	a := fixture(t)
	call := &pendingCall{Call: session.Call{Name: "read", Arguments: json.RawMessage(`{"path":"one"}`)}, wanted: json.RawMessage(`{"path":"one"}`), changedBy: []string{"the user"}}
	p := &preparedCall{definition: plugin.ToolDefinition{Preview: plugin.ToolPreview{Subject: "/path"}}}
	if got := a.subjectOf(call, p); got != "one" {
		t.Fatalf("%q", got)
	}
	call.Arguments = json.RawMessage(`{"path":"two"}`)
	if got := a.subjectOf(call, p); got != "" {
		t.Fatalf("%q", got)
	}
}
