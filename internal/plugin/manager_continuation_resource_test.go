package plugin

import (
	"strings"
	"testing"
)

// submitReceiptAttempt separates observer admission from the scheduled consumption transaction.
func submitReceiptAttempt(t *testing.T, r *Runtime, snapshot map[string]any) Result {
	t.Helper()
	wake := submitManagerCommand(t, r, "wake", "")
	if wake.Err != nil || len(wake.Effects) != 1 {
		t.Fatalf("receipt wake: %+v", wake)
	}
	observed := deliverManagerEvent(t, r, wake.Effects[0])
	if observed.Err != nil || len(observed.Effects) != 1 || observed.Effects[0].Name != "schedule.callback" {
		t.Fatalf("receipt observer: %+v", observed)
	}
	pending, err := r.Submit(observed.Effects[0].Argument, "", snapshot, r.Manifest().Config)
	if err != nil {
		t.Fatal(err)
	}
	return receiveResult(t, pending)
}

// TestManagerResourceReceiptReadiness preserves ownership until a ready attempt is accepted.
func TestManagerResourceReceiptReadiness(t *testing.T) {
	r := openManagerRuntime(t, `local receipts = require("wraith.manager.install_continuations")
local resource = wraith.events.match_async({}, nil, function() end)
local options = {
	resource = resource,
	ready = function(ctx)
		return ctx.ready
	end,
}
receipts.add("operation", function(ctx)
	if ctx.fail then
		error("attempt failed")
	end
	wraith.notify(ctx.value)
	return false
end, options)
options.resource = "changed"
options.ready = function()
	error("mutated options escaped")
end
wraith.commands.create("wake", function()
	receipts.wake("operation")
end)
wraith.commands.create("inspect", function(ctx)
	assert(#receipts.pending() == tonumber(ctx.argument))
end, "inspect", { arguments = true })`)
	id := r.Manifest().Resources[0]
	if err := r.Activate([]string{id}); err != nil {
		t.Fatal(err)
	}
	receiveResource(t, r)

	waiting := submitReceiptAttempt(t, r, map[string]any{"ready": false})
	if waiting.Err != nil || waiting.Manifest != nil || len(waiting.Effects) != 0 {
		t.Fatalf("not-ready receipt consumed: %+v", waiting)
	}
	for _, ready := range []any{nil, 1, "true"} {
		result := submitReceiptAttempt(t, r, map[string]any{"ready": ready})
		if result.Err == nil || !strings.Contains(result.Err.Error(), "must return a boolean") || result.Manifest != nil || len(result.Effects) != 0 {
			t.Fatalf("invalid readiness escaped rollback: %+v", result)
		}
	}
	failed := submitReceiptAttempt(t, r, map[string]any{"ready": true, "fail": true})
	if failed.Err == nil || !strings.Contains(failed.Err.Error(), "attempt failed") || failed.Manifest != nil || len(failed.Effects) != 0 {
		t.Fatalf("failed attempt escaped rollback: %+v", failed)
	}
	managerCommand(t, r, "inspect", "1")

	for _, accepted := range []bool{false, true} {
		result := submitReceiptAttempt(t, r, map[string]any{"ready": true, "value": "fresh context"})
		if result.Err != nil || result.Manifest == nil || len(result.Effects) != 2 || result.Effects[0].Name != "resource.release" || result.Effects[0].Argument != id || result.Effects[1].Argument != "fresh context" {
			t.Fatalf("cleanup did not precede attempt effects: %+v", result)
		}
		if _, err := r.services.Status(id, "config"); err != nil {
			t.Fatal("staged cleanup released handle:", err)
		}
		if err := r.Acknowledge(result.Revision, accepted); err != nil {
			t.Fatal(err)
		}
		if !accepted {
			managerCommand(t, r, "inspect", "1")
			continue
		}
		r.DiscardResources([]string{id})
		managerCommand(t, r, "inspect", "0")
		if _, err := r.services.Status(id, "config"); err == nil {
			t.Fatal("accepted cleanup retained handle")
		}
	}
}

// TestManagerResourceReceiptCancellation stages active worker cleanup with receipt removal.
func TestManagerResourceReceiptCancellation(t *testing.T) {
	r := openManagerRuntime(t, `local receipts = require("wraith.manager.install_continuations")
local resource = wraith.timer.start(60000, function() end)
local receipt = receipts.add("operation", function() end, { resource = resource })
wraith.commands.create("cancel", function()
	assert(receipts.cancel(receipt))
	assert(not pcall(receipts.add, "duplicate", function() end, { resource = resource }))
end)
wraith.commands.create("inspect", function(ctx)
	assert(#receipts.pending() == tonumber(ctx.argument))
end, "inspect", { arguments = true })
wraith.commands.create("late", function()
	receipts.wake("operation", receipt)
end)`)
	id := r.Manifest().Resources[0]
	if err := r.Activate([]string{id}); err != nil {
		t.Fatal(err)
	}
	for _, accepted := range []bool{false, true} {
		result := submitManagerCommand(t, r, "cancel", "")
		if result.Err != nil || result.Manifest == nil || len(result.Effects) != 1 || result.Effects[0].Name != "resource.release" || result.Effects[0].Argument != id {
			t.Fatalf("cancellation did not stage cleanup: %+v", result)
		}
		if err := r.Acknowledge(result.Revision, accepted); err != nil {
			t.Fatal(err)
		}
		if !accepted {
			managerCommand(t, r, "inspect", "1")
			if status, err := r.services.Status(id, "config"); err != nil || status["state"] != "running" {
				t.Fatalf("rejected cancellation stopped worker: %+v, %v", status, err)
			}
			continue
		}
		r.DiscardResources([]string{id})
		managerCommand(t, r, "inspect", "0")
	}
	late := submitManagerCommand(t, r, "late", "")
	if late.Err != nil || len(late.Effects) != 0 {
		t.Fatalf("late wake dispatched consumed receipt: %+v", late)
	}
}
