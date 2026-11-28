package plugin

import (
	"strings"
	"testing"
)

const startupReplayFixture = `
local receipts = require("wraith.manager.install_continuations")

local generation = 0
package.preload.fixture = function()
	generation = generation + 1
	local identity = generation
	return {
		setup = function() end,
		identity = function()
			return identity
		end,
	}
end
wraith.plugins.load("fixture", {}, { dependency = false })

local loader = {
	refresh = function() end,
	available = function()
		return true
	end,
	initialize_one = function()
		return false
	end,
	identity = function(name)
		assert(name == "fixture")
		return wraith.plugins.call("fixture", "identity")
	end,
}

local store = {
	status = function() end,
	inspect = function()
		return {}
	end,
	missing = function()
		return {}
	end,
	cancel = function() end,
}

local startup = require("wraith.manager.startup").new(
	{ ordered = { { name = "fixture" } }, start = {} },
	store,
	loader,
	function() end,
	function() end
)

wraith.commands.create("queue", function(ctx)
	local names = { "fixture" }
	local context = { target = "original", session = { id = "session" } }
	if ctx.argument == "large" then
		context.payload = string.rep("x", 131072)
	end
	if ctx.argument == "truncated" then
		context.argument_truncated = true
	end

	startup.queue(function()
		wraith.notify("action")
	end, names, context)
	names[1] = "changed"
	context.target, context.session.id = "changed", "changed"
end)

wraith.commands.create("finish", function()
	startup.step()
end)
wraith.commands.create("retry", function()
	startup.retry()
end)
wraith.commands.create("cancel", function()
	startup.cancel()
end)

wraith.commands.create("replace", function()
	wraith.plugins.unload("fixture")
	package.loaded.fixture = nil
	wraith.plugins.load("fixture", {}, { dependency = false })
end)

wraith.commands.create("inspect", function(ctx)
	assert(wraith.plugins.state("fixture") == "loaded")
	assert(tostring(startup.pending()) .. ":" .. #receipts.pending() == ctx.argument)
end)
`

// TestManagerStartupReplayUsesAcceptedCompletion preserves queued intent across final publication.
func TestManagerStartupReplayUsesAcceptedCompletion(t *testing.T) {
	for _, mode := range []string{
		"accepted", "rejected then resumed", "rejected then cancelled", "accepted then cancelled",
		"target changed", "session changed", "lifecycle replaced", "lifecycle replaced before completion",
	} {
		t.Run(mode, func(t *testing.T) {
			r := openManagerRuntime(t, startupReplayFixture)
			managerCommand(t, r, "queue", "")
			if mode == "lifecycle replaced before completion" {
				managerCommand(t, r, "replace", "")
			}
			final := submitManagerCommand(t, r, "finish", "")
			if final.Err != nil || final.Manifest == nil || len(final.Effects) != 1 {
				t.Fatalf("final startup publication: %+v", final)
			}
			rejected := strings.HasPrefix(mode, "rejected")
			if err := r.Acknowledge(final.Revision, !rejected); err != nil {
				t.Fatal(err)
			}
			if rejected {
				managerCommand(t, r, "inspect", "true:1")
				if mode == "rejected then cancelled" {
					managerCommand(t, r, "cancel", "")
					managerCommand(t, r, "inspect", "false:0")
					stale := submitManagerCommand(t, r, "finish", "")
					if stale.Err != nil || stale.Manifest != nil || len(stale.Effects) != 0 {
						t.Fatalf("cancelled startup resumed: %+v", stale)
					}
					return
				}
				if mode == "rejected then resumed" {
					final = submitManagerCommand(t, r, "finish", "")
					if final.Err != nil || final.Manifest == nil || len(final.Effects) != 1 {
						t.Fatalf("resumed startup publication: %+v", final)
					}
					if err := r.Acknowledge(final.Revision, true); err != nil {
						t.Fatal(err)
					}
				}
			}

			observed := deliverManagerEvent(t, r, final.Effects[0])
			if observed.Err != nil || observed.Manifest != nil || len(observed.Effects) != 1 || observed.Effects[0].Name != "schedule.callback" {
				t.Fatalf("queued completion did not defer action: %+v", observed)
			}
			cancelled := strings.HasSuffix(mode, "cancelled")
			if cancelled {
				managerCommand(t, r, "cancel", "")
				managerCommand(t, r, "inspect", "false:0")
			} else if mode == "lifecycle replaced" {
				managerCommand(t, r, "replace", "")
			}

			context := map[string]any{"target": "original", "session": map[string]any{"id": "session"}}
			problem := ""
			switch mode {
			case "target changed":
				context["target"], problem = "other", "queued package target changed"
			case "session changed":
				context["session"], problem = map[string]any{"id": "other"}, "queued package session changed"
			case "lifecycle replaced", "lifecycle replaced before completion":
				problem = "queued package lifecycle changed"
			}
			pending, err := r.Submit(observed.Effects[0].Argument, "", context, r.Manifest().Config)
			if err != nil {
				t.Fatal(err)
			}
			result := receiveResult(t, pending)
			if problem != "" {
				if result.Err == nil || !strings.Contains(result.Err.Error(), problem) || result.Manifest != nil || len(result.Effects) != 0 {
					t.Fatalf("stale intent ran: %+v, want %s", result, problem)
				}
				managerCommand(t, r, "inspect", "false:1")
			} else if cancelled {
				if result.Err != nil || result.Manifest != nil || len(result.Effects) != 0 {
					t.Fatalf("cancelled intent ran: %+v", result)
				}
			} else {
				if result.Err != nil || result.Manifest == nil || len(result.Effects) != 1 || result.Effects[0].Argument != "action" {
					t.Fatalf("accepted intent did not run: %+v", result)
				}
				if err := r.Acknowledge(result.Revision, true); err != nil {
					t.Fatal(err)
				}
				managerCommand(t, r, "inspect", "false:0")
			}
		})
	}
}

// TestManagerStartupRetriesRejectedActionPublication retains intent after startup itself has completed.
func TestManagerStartupRetriesRejectedActionPublication(t *testing.T) {
	r := openManagerRuntime(t, startupReplayFixture)
	managerCommand(t, r, "queue", "")
	final := submitManagerCommand(t, r, "finish", "")
	if final.Err != nil || final.Manifest == nil || len(final.Effects) != 1 {
		t.Fatalf("final startup publication: %+v", final)
	}
	if err := r.Acknowledge(final.Revision, true); err != nil {
		t.Fatal(err)
	}

	wake := final.Effects[0]
	for attempt := range 2 {
		observed := deliverManagerEvent(t, r, wake)
		if observed.Err != nil || observed.Manifest != nil || len(observed.Effects) != 1 || observed.Effects[0].Name != "schedule.callback" {
			t.Fatalf("queued action wake: %+v", observed)
		}
		context := map[string]any{"target": "original", "session": map[string]any{"id": "session"}}
		pending, err := r.Submit(observed.Effects[0].Argument, "", context, r.Manifest().Config)
		if err != nil {
			t.Fatal(err)
		}
		result := receiveResult(t, pending)
		if result.Err != nil || result.Manifest == nil || len(result.Effects) != 1 || result.Effects[0].Argument != "action" {
			t.Fatalf("queued action publication: %+v", result)
		}
		if err := r.Acknowledge(result.Revision, attempt == 1); err != nil {
			t.Fatal(err)
		}
		if attempt == 0 {
			managerCommand(t, r, "inspect", "false:1")
			retry := submitManagerCommand(t, r, "retry", "")
			if retry.Err != nil || retry.Manifest != nil || len(retry.Effects) != 1 {
				t.Fatalf("retry did not wake retained intent: %+v", retry)
			}
			wake = retry.Effects[0]
		}
	}
	managerCommand(t, r, "inspect", "false:0")
	retry := submitManagerCommand(t, r, "retry", "")
	if retry.Err == nil || !strings.Contains(retry.Err.Error(), "no pending package startup or actions") || retry.Manifest != nil || len(retry.Effects) != 0 {
		t.Fatalf("consumed action was retried: %+v", retry)
	}
}

// TestManagerStartupRejectsUnusableQueuedContext fails before retaining an oversized or truncated action.
func TestManagerStartupRejectsUnusableQueuedContext(t *testing.T) {
	for _, mode := range []string{"large", "truncated"} {
		t.Run(mode, func(t *testing.T) {
			r := openManagerRuntime(t, startupReplayFixture)
			result := submitManagerCommand(t, r, "queue", mode)
			if result.Err == nil || !strings.Contains(result.Err.Error(), "queued package") || result.Manifest != nil || len(result.Effects) != 0 {
				t.Fatalf("invalid context retained queued work: %+v", result)
			}
			managerCommand(t, r, "inspect", "true:0")
		})
	}
}
