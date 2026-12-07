package plugin

import (
	"slices"
	"strings"
	"testing"

	lua "github.com/yuin/gopher-lua"
)

// countingCompleter settles its own request, so it stays a valid completer once typed returns are collected.
const countingCompleter = `function(ctx)
	completer_runs = (completer_runs or 0) + 1
	wraith.invocation.fail(ctx.invocation.id, "probe")
end`

// replacingCommand swaps the fixture pair for a same-owner replacement with its own counter.
const replacingCommand = `
wraith.commands.create("change", function()
	register_pair("probe", function() end, function(ctx)
		replacement_runs = (replacement_runs or 0) + 1
		wraith.invocation.fail(ctx.invocation.id, "probe")
	end, true)
end)
`

// holdingCompleter defers its own request through the public api and counts every later entry.
const holdingCompleter = `function(ctx)
	completer_runs = (completer_runs or 0) + 1
	held_handle = wraith.invocation.defer(ctx.invocation.id, function(next)
		continuation_runs = (continuation_runs or 0) + 1
		wraith.invocation.fail(next.invocation.id, "probe")
	end, {
		cleanup = function(reason)
			cleanup_reasons = (cleanup_reasons or "") .. reason .. ";"
		end,
	})
end`

// overlayCommands cover the fixture pair from a second owner, so uncovering restores the original ids.
// hold defers whatever request the command runs under, and queue resumes the recorded handle.
const overlayCommands = `
package.preload.overlay = function()
	return {
		setup = function()
			register_pair("probe", function() end, function(ctx)
				replacement_runs = (replacement_runs or 0) + 1
				wraith.invocation.fail(ctx.invocation.id, "probe")
			end, true)
		end,
	}
end
wraith.commands.create("cover", function()
	wraith.plugins.load("overlay")
end)
wraith.commands.create("uncover", function()
	wraith.plugins.unload("overlay")
end)
wraith.commands.create("hold", function(ctx)
	held_handle = wraith.invocation.defer(ctx.invocation.id, function(next)
		continuation_runs = (continuation_runs or 0) + 1
		wraith.invocation.fail(next.invocation.id, "probe")
	end)
end)
wraith.commands.create("queue", function()
	assert(wraith.invocation.resume(held_handle))
end)
`

// scriptedCompleter runs the reply script a test installed, so one fixture serves many reply cases.
// it passes the script's results through, so a script settles by returning or by replying.
const scriptedCompleter = `function(ctx)
	completer_runs = (completer_runs or 0) + 1
	return reply_script(ctx)
end`

// queuedRequest is admitted work that left the queue but has not entered Lua.
type queuedRequest struct {
	request request
	reply   <-chan Result
}

// completionActorFixture registers one private pair around a completer source on the sole test-owned actor.
// the provider supplies an unrelated live request, and setup runs before the runtime snapshots its catalog.
func completionActorFixture(t *testing.T, completer, setup string) (*engine, *Runtime, InvocationRequest) {
	t.Helper()
	return completionActorOn(t, commandAdmissionFixture(t), completer, setup)
}

// completionActorOn builds the same fixture on an engine the test loaded with its own host actions.
func completionActorOn(t *testing.T, e *engine, completer, setup string) (*engine, *Runtime, InvocationRequest) {
	t.Helper()
	installCompletionRegistration(e)
	installDeferredTestAdapters(e)
	if err := e.L.DoString(`
wraith.providers.register("ambient", {
	models = function() end,
	show = function() end,
	chat = function() end,
})
register_pair("probe", function()
	execute_runs = (execute_runs or 0) + 1
end, ` + completer + `)
wraith.commands.create("ordinary", function() end)
` + setup); err != nil {
		t.Fatal(err)
	}
	e.acceptExtensions()
	r := deferredActor(t, e)
	return e, r, completionActorRequest(t, r, "probe")
}

// completionActorRequest derives a native envelope from the accepted catalog rather than from literal ids.
func completionActorRequest(t *testing.T, r *Runtime, name string) InvocationRequest {
	t.Helper()
	entry, ok := r.Manifest().LookupCommand(name)
	if !ok || entry.Complete == "" {
		t.Fatalf("command %q has no accepted completer", name)
	}
	query, err := NewCompletionQuery(entry.Binding, "/"+name+" café tail", len("/"+name+" café"), "slash", false)
	if err != nil {
		t.Fatal(err)
	}
	return InvocationRequest{
		Binding: InvocationBinding{Kind: "completion", Name: entry.Binding.Name, Method: "complete", Owner: entry.Binding.Owner, Lease: entry.Binding.Lease, Callback: entry.Complete},
		Completion: &CommandCompletion{
			Binding: entry.Binding, Callback: entry.Complete, Query: query,
			Input: CompletionInput{Generation: 1, Target: strings.Repeat("a", 64), Digest: strings.Repeat("b", 64), Keys: strings.Repeat("c", 64), Session: "session", Focus: "prompt", Mode: "prompt.insert"},
		},
	}
}

// heldCompletion is a live completion whose completer deferred it, beside an unrelated provider request.
type heldCompletion struct {
	e              *engine
	r              *Runtime
	request        InvocationRequest
	call, producer *Invocation
	handle         string
}

// heldCompletionFixture accepts the completer's hold, leaving the producer free to resume it later.
func heldCompletionFixture(t *testing.T) heldCompletion {
	t.Helper()
	return heldCompletionWith(t, holdingCompleter)
}

// heldCompletionWith does the same for any completer that records its hold in held_handle.
func heldCompletionWith(t *testing.T, completer string) heldCompletion {
	t.Helper()
	e, r, request := completionActorFixture(t, completer, overlayCommands)
	producer, _ := beginTestInvocation(t, r, `{}`)
	call, err := r.BeginInvocation(t.Context(), request)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(call.Close)

	result := invokeQueued(t, e, r, claimCompletion(t, e, r, nil))
	if result.Err != nil || result.Manifest == nil || result.Invocation != call.ID {
		t.Fatalf("completer did not stage its hold: %+v", result)
	}
	publishDeferredResult(t, e, r, true, nil)
	return heldCompletion{e: e, r: r, request: request, call: call, producer: producer, handle: luaText(e, "held_handle")}
}

// acceptCompletionCommand runs a fixture command under an optional ambient request and accepts its registry.
func acceptCompletionCommand(t *testing.T, e *engine, r *Runtime, name, invocation string) {
	t.Helper()
	stageCompletionPublication(t, e, r, name, invocation)
	publishDeferredResult(t, e, r, true, nil)
}

// claimCompletion consumes the next native notice and dequeues its typed request without entering Lua.
func claimCompletion(t *testing.T, e *engine, r *Runtime, snapshot any) queuedRequest {
	t.Helper()
	return claimCompletionNotice(t, e, r, receiveInvocationNotice(t, r.invocations), snapshot)
}

// claimCompletionNotice claims a notice the test already holds, so it can be delayed or altered first.
func claimCompletionNotice(t *testing.T, e *engine, r *Runtime, start InvocationStart, snapshot any) queuedRequest {
	t.Helper()
	reply, err := r.SubmitInvocation(start, snapshot, e.manifest.Config)
	if err != nil {
		t.Fatal(err)
	}
	return queuedRequest{request: <-r.queue, reply: reply}
}

// invokeQueued runs dequeued work on the test actor and releases its waiter like the serve loop does.
func invokeQueued(t *testing.T, e *engine, r *Runtime, queued queuedRequest) Result {
	t.Helper()
	result := e.invoke(t.Context(), queued.request)
	queued.request.reply.resolve(result)
	r.mu.Lock()
	delete(r.waiting, queued.request.reply)
	r.mu.Unlock()
	return receiveResult(t, queued.reply)
}

// commitCompletionReplies plays the host by committing each staged reply in order.
func commitCompletionReplies(t *testing.T, r *Runtime, result Result) {
	t.Helper()
	for _, effect := range result.Effects {
		reply, ok := effect.Data.(InvocationEffect)
		if effect.Name != "invocation.reply" || !ok {
			continue
		}
		if err := r.CommitInvocation(reply); err != nil {
			t.Fatal(err)
		}
	}
}

// runProbeCompletion drives one request from native admission to the completer's own terminal reply.
func runProbeCompletion(t *testing.T, e *engine, r *Runtime, request InvocationRequest) {
	t.Helper()
	call, err := r.BeginInvocation(t.Context(), request)
	if err != nil {
		t.Fatal(err)
	}
	defer call.Close()

	result := invokeQueued(t, e, r, claimCompletion(t, e, r, nil))
	if result.Err != nil || result.Manifest != nil || result.Invocation != call.ID {
		t.Fatalf("typed completion did not run for its own request: %+v", result)
	}
	commitCompletionReplies(t, r, result)
	if event := receiveCompletionTerminal(t, call); event.Error != "probe" {
		t.Fatalf("completer did not settle its request: %+v", event)
	}
}

// runCompletionScript sends one fresh request through scriptedCompleter with the given statements as its body.
func runCompletionScript(t *testing.T, e *engine, r *Runtime, request InvocationRequest, body string) (*Invocation, Result) {
	t.Helper()
	return runCompletionScriptIn(t, e, r, request, nil, body)
}

// runCompletionScriptIn also supplies the workspace snapshot the callback context is built from.
func runCompletionScriptIn(t *testing.T, e *engine, r *Runtime, request InvocationRequest, snapshot any, body string) (*Invocation, Result) {
	t.Helper()
	setLuaScript(t, e, "reply_script", body)
	call, err := r.BeginInvocation(t.Context(), request)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(call.Close)

	result := invokeQueued(t, e, r, claimCompletion(t, e, r, snapshot))
	if result.Invocation != call.ID {
		t.Fatalf("scripted completer did not run for its own request: %+v", result)
	}
	return call, result
}

// completionReplies lists the native replies a callback staged, in order.
func completionReplies(result Result) []InvocationEffect {
	var replies []InvocationEffect
	for _, effect := range result.Effects {
		if reply, ok := effect.Data.(InvocationEffect); ok && effect.Name == "invocation.reply" {
			replies = append(replies, reply)
		}
	}
	return replies
}

// requireCompleterPrivate checks a retained id against the public routes its role closes.
func requireCompleterPrivate(t *testing.T, e *engine, r *Runtime, id string) {
	t.Helper()
	if !completerID(id) || e.functions[id] == nil || e.callbackOwners[id] == "" {
		t.Fatalf("completer %q lost its role or its retained function", id)
	}
	if slices.Contains(e.manifest.Callbacks, id) || slices.Contains(r.Manifest().Callbacks, id) || e.actions[id] {
		t.Fatalf("completer %q became public", id)
	}
	if _, err := r.Submit(id, "", nil, e.manifest.Config); err == nil || len(r.queue) != 0 || len(r.waiting) != 0 {
		t.Fatalf("completer %q was admitted as an ordinary callback: %v", id, err)
	}
}

// luaCount reads a counter that fixture callbacks keep in a Lua global.
func luaCount(e *engine, name string) int {
	return int(lua.LVAsNumber(e.L.GetGlobal(name)))
}

// luaText reads an observation that a fixture callback recorded as a string.
func luaText(e *engine, name string) string {
	return lua.LVAsString(e.L.GetGlobal(name))
}

// setLuaText hands fixture Lua a value such as a private id that a plugin could only have guessed.
func setLuaText(e *engine, name, value string) {
	e.L.SetGlobal(name, lua.LString(value))
}
