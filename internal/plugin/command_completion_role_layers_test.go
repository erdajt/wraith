package plugin

import (
	"reflect"
	"slices"
	"testing"
)

// retainedCompleters lists every completer function the engine still holds.
func retainedCompleters(e *engine) []string {
	var ids []string
	for id := range e.functions {
		if completerID(id) {
			ids = append(ids, id)
		}
	}
	slices.Sort(ids)
	return ids
}

// TestCompletionRoleSurvivesHiddenLayers covers a lower pair under another owner's replacement or tombstone.
func TestCompletionRoleSurvivesHiddenLayers(t *testing.T) {
	for _, operation := range []string{"replace", "delete"} {
		t.Run(operation, func(t *testing.T) {
			e, r, request := completionActorFixture(t, countingCompleter, `
package.preload.upper = function()
	return {
		setup = function()
			if upper_operation == "delete" then
				wraith.commands.delete("probe")
				return
			end
			register_pair("probe", function() end, function(ctx)
				upper_runs = (upper_runs or 0) + 1
				wraith.invocation.fail(ctx.invocation.id, "probe")
			end, true)
		end,
	}
end
wraith.commands.create("cover", function()
	wraith.plugins.load("upper")
end)
wraith.commands.create("uncover", function()
	wraith.plugins.unload("upper")
end)
`)
			setLuaText(e, "upper_operation", operation)
			hidden := request.Binding.Callback

			stageCompletionPublication(t, e, r, "cover", "")
			publishDeferredResult(t, e, r, true, nil)
			e.pruneCallbacks()
			if layers := e.commandLayers["probe"]; len(layers) != 2 || layers[0].command.Complete != hidden || layers[1].deleted != (operation == "delete") {
				t.Fatalf("fixture did not cover the lower pair: %+v", layers)
			}
			requireCompleterPrivate(t, e, r, hidden)
			rejectCompletionRequest(t, r, request)

			covering, visible := r.Manifest().LookupCommand("probe")
			if visible != (operation == "replace") {
				t.Fatalf("covering layer published the wrong catalog entry: %+v", covering)
			}
			if visible {
				if covering.Complete == hidden || e.callbackOwners[covering.Complete] == e.callbackOwners[hidden] {
					t.Fatal("covering owner shared the hidden completer")
				}
				requireCompleterPrivate(t, e, r, covering.Complete)
				runProbeCompletion(t, e, r, completionActorRequest(t, r, "probe"))
				if luaCount(e, "upper_runs") != 1 || luaCount(e, "completer_runs") != 0 {
					t.Fatal("covered catalog ran the hidden completer")
				}
			}

			stageCompletionPublication(t, e, r, "uncover", "")
			publishDeferredResult(t, e, r, true, nil)
			e.pruneCallbacks()
			restored := completionActorRequest(t, r, "probe")
			if restored.Binding.Callback != hidden || !slices.Equal(retainedCompleters(e), []string{hidden}) {
				t.Fatalf("owner removal did not restore exactly the hidden completer: %v", retainedCompleters(e))
			}
			requireCompleterPrivate(t, e, r, hidden)
			runProbeCompletion(t, e, r, restored)
			if luaCount(e, "completer_runs") != 1 {
				t.Fatal("restored completer did not run for its own request")
			}
		})
	}
}

// TestCompletionRoleSurvivesFailedSetup rolls a replacement pair back through a real package savepoint.
func TestCompletionRoleSurvivesFailedSetup(t *testing.T) {
	e, r, request := completionActorFixture(t, countingCompleter, `
package.preload.broken = function()
	return {
		setup = function()
			register_pair("probe", function() end, function(ctx)
				failed_runs = (failed_runs or 0) + 1
				wraith.invocation.fail(ctx.invocation.id, "probe")
			end, true)
			error("setup failed")
		end,
	}
end
wraith.commands.create("break", function()
	break_result = pcall(wraith.plugins.load, "broken") and "loaded" or "refused"
end)
`)
	original, _ := r.Manifest().LookupCommand("probe")
	call, err := r.BeginInvocation(t.Context(), request)
	if err != nil {
		t.Fatal(err)
	}
	defer call.Close()

	breaker, _ := r.Manifest().LookupCommand("break")
	serial := e.serial
	result := invokeDeferredRequest(t, e, r, breaker.Binding.Callback, "", nil)
	if result.Err != nil || luaText(e, "break_result") != "refused" || e.serial < serial+2 {
		t.Fatalf("fixture did not fail a setup that allocated a pair: %+v", result)
	}
	// a failed load may still propose a registry; whatever it proposes must keep the accepted pair.
	if result.Manifest != nil {
		if entry, _ := result.Manifest.LookupCommand("probe"); !reflect.DeepEqual(entry, original) {
			t.Fatalf("failed setup proposed its pair: %+v", entry)
		}
		publishDeferredResult(t, e, r, true, nil)
	}
	e.pruneCallbacks()

	if entry, ok := e.manifest.LookupCommand("probe"); !ok || !reflect.DeepEqual(entry, original) || len(e.commandLayers["probe"]) != 1 {
		t.Fatalf("failed setup changed the accepted pair: %+v", entry)
	}
	if _, loaded := e.packages["broken"]; loaded || !slices.Equal(retainedCompleters(e), []string{original.Complete}) {
		t.Fatalf("failed setup leaked a completer or its package: %v", retainedCompleters(e))
	}
	requireCompleterPrivate(t, e, r, original.Complete)

	result = invokeQueued(t, e, r, claimCompletion(t, e, r, nil))
	if result.Err != nil || result.Invocation != call.ID || luaCount(e, "completer_runs") != 1 || luaCount(e, "failed_runs") != 0 {
		t.Fatalf("request admitted before the failed setup did not run its completer: %+v", result)
	}
	commitCompletionReplies(t, r, result)
	if event := receiveCompletionTerminal(t, call); event.Error != "probe" {
		t.Fatalf("completer did not settle its request: %+v", event)
	}
}

// TestCompletionRoleSurvivesRejectedPublication restores the accepted generation and drops the proposed one.
func TestCompletionRoleSurvivesRejectedPublication(t *testing.T) {
	e, r, request := completionActorFixture(t, countingCompleter, replacingCommand)
	original, _ := r.Manifest().LookupCommand("probe")
	call, err := r.BeginInvocation(t.Context(), request)
	if err != nil {
		t.Fatal(err)
	}
	defer call.Close()

	result := stageCompletionPublication(t, e, r, "change", "")
	candidate, _ := result.Manifest.LookupCommand("probe")
	if !completerID(candidate.Complete) || candidate.Complete == original.Complete || e.functions[candidate.Complete] == nil {
		t.Fatalf("replacement did not stage its own completer: %q", candidate.Complete)
	}
	publishDeferredResult(t, e, r, false, nil)
	e.pruneCallbacks()

	staged, _ := e.manifest.LookupCommand("probe")
	if entry, ok := r.Manifest().LookupCommand("probe"); !ok || !reflect.DeepEqual(entry, original) || !reflect.DeepEqual(staged, original) {
		t.Fatalf("rejected publication changed the accepted pair: %+v", entry)
	}
	if !slices.Equal(retainedCompleters(e), []string{original.Complete}) || !r.InvocationValid(call.ID) || !r.CompletionValid(call.ID, *request.Completion) {
		t.Fatalf("rejected publication kept its completer or settled live work: %v", retainedCompleters(e))
	}
	requireCompleterPrivate(t, e, r, original.Complete)
	if _, err := r.Submit(candidate.Complete, "", nil, e.manifest.Config); err == nil || len(r.queue) != 0 || len(r.waiting) != 0 {
		t.Fatalf("rejected completer id lost its refusal: %v", err)
	}

	result = invokeQueued(t, e, r, claimCompletion(t, e, r, nil))
	if result.Err != nil || result.Invocation != call.ID || luaCount(e, "completer_runs") != 1 || luaCount(e, "replacement_runs") != 0 {
		t.Fatalf("request admitted before the rejection did not run its completer: %+v", result)
	}
	commitCompletionReplies(t, r, result)
	if event := receiveCompletionTerminal(t, call); event.Error != "probe" {
		t.Fatalf("completer did not settle its request: %+v", event)
	}
}
