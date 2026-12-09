package plugin

import "testing"

// TestManagerResourceReceiptPrunesRetiredBirths reuses receipt capacity after rejected and accepted registrations.
// a final callback prunes the last released callback before the retained registrations are compared.
func TestManagerResourceReceiptPrunesRetiredBirths(t *testing.T) {
	r := openManagerRuntime(t, `local receipts = require("wraith.manager.install_continuations")
local receipt
local status = wraith.resource.status
local missing, repeats, lookups = {}, 0, 0
wraith.resource.status = function(id)
	lookups = lookups + 1
	local ok, result = pcall(status, id)
	if not ok then
		if missing[id] then
			repeats = repeats + 1
		end
		missing[id] = true
		error(result)
	end
	return result
end
wraith.commands.create("inspect", function()
	local retired = 0
	for _ in pairs(missing) do
		retired = retired + 1
	end
	assert(retired >= 140, "retired handles were not inspected")
	assert(repeats == 0, "retired handle repeatedly queried after pruning")
	assert(lookups < 140 * 8, "receipt bookkeeping work did not remain linear")
end)
wraith.commands.create("add", function()
	assert(#receipts.pending() == 0)
	local resource = wraith.events.match_async({}, nil, function() end)
	receipt = receipts.add("operation", function() end, { resource = resource })
end)
wraith.commands.create("cancel", function()
	assert(receipts.cancel(receipt))
end)`)
	baseline := len(r.Manifest().Callbacks)
	for cycle := range 140 {
		added := submitManagerCommand(t, r, "add", "")
		if added.Err != nil || added.Manifest == nil || len(added.Effects) != 1 || added.Effects[0].Name != "resource.activate" {
			t.Fatalf("cycle %d registration: %+v", cycle, added)
		}
		id := added.Effects[0].Argument
		accepted := cycle%2 == 0
		if err := r.Acknowledge(added.Revision, accepted); err != nil {
			t.Fatal(err)
		}
		if accepted {
			cancelled := submitManagerCommand(t, r, "cancel", "")
			if cancelled.Err != nil || cancelled.Manifest == nil || len(cancelled.Effects) != 1 || cancelled.Effects[0].Name != "resource.release" || cancelled.Effects[0].Argument != id {
				t.Fatalf("cycle %d cancellation: %+v", cycle, cancelled)
			}
			if err := r.Acknowledge(cancelled.Revision, true); err != nil {
				t.Fatal(err)
			}
			r.DiscardResources([]string{id})
		}
		if _, err := r.services.Status(id, "config"); err == nil {
			t.Fatalf("cycle %d retained retired resource", cycle)
		}
		r.services.mu.Lock()
		retained := len(r.services.records)
		r.services.mu.Unlock()
		if retained != 0 {
			t.Fatalf("cycle %d retained %d resources", cycle, retained)
		}
	}

	added := submitManagerCommand(t, r, "add", "")
	if added.Err != nil || added.Manifest == nil {
		t.Fatalf("final registration: %+v", added)
	}
	if err := r.Acknowledge(added.Revision, false); err != nil {
		t.Fatal(err)
	}
	managerCommand(t, r, "inspect", "")
	if got := len(r.Manifest().Callbacks); got != baseline {
		t.Fatalf("retained callbacks = %d, want %d", got, baseline)
	}
}

// TestManagerContinuationTargetedWake keeps operation and listener boundaries on explicit retries.
func TestManagerContinuationTargetedWake(t *testing.T) {
	r := openManagerRuntime(t, `local receipts = require("wraith.manager.install_continuations")
local first = receipts.add("first", function()
	wraith.notify("first")
end)
receipts.add("first", function()
	wraith.notify("sibling")
end)
local other = receipts.add("other", function()
	error("wrong operation ran")
end)
local foreign = wraith.events.on("test.foreign", function()
	error("foreign listener ran")
end)
wraith.commands.create("wake", function(ctx)
	if ctx.argument == "foreign" then
		receipts.wake("first", foreign)
	elseif ctx.argument == "wrong" then
		receipts.wake("first", other)
	else
		receipts.wake("first", first)
	end
end, "wake", { arguments = true })`)
	foreign := submitManagerCommand(t, r, "wake", "foreign")
	if foreign.Err != nil || len(foreign.Effects) != 0 {
		t.Fatalf("foreign listener was targeted: %+v", foreign)
	}
	wrong := submitManagerCommand(t, r, "wake", "wrong")
	if wrong.Err != nil || len(wrong.Effects) != 1 {
		t.Fatalf("wrong-operation dispatch: %+v", wrong)
	}
	ignored := deliverManagerEvent(t, r, wrong.Effects[0])
	if ignored.Err != nil || len(ignored.Effects) != 0 {
		t.Fatalf("target bypassed operation filter: %+v", ignored)
	}
	first := submitReceiptAttempt(t, r, nil)
	if first.Err != nil || first.Manifest == nil || len(first.Effects) != 1 || first.Effects[0].Argument != "first" {
		t.Fatalf("target dispatched sibling: %+v", first)
	}
	if err := r.Acknowledge(first.Revision, true); err != nil {
		t.Fatal(err)
	}
	late := submitManagerCommand(t, r, "wake", "")
	if late.Err != nil || len(late.Effects) != 0 {
		t.Fatalf("late completion dispatched siblings: %+v", late)
	}
}

// TestManagerResourceReceiptCancelAll releases a batch only after its removal is accepted.
func TestManagerResourceReceiptCancelAll(t *testing.T) {
	r := openManagerRuntime(t, `local receipts = require("wraith.manager.install_continuations")
for index = 1, 2 do
	local resource = wraith.timer.start(60000, function() end)
	receipts.add("batch", function() end, { resource = resource })
end
wraith.commands.create("cancel", function()
	receipts.cancel_all()
end)
wraith.commands.create("inspect", function(ctx)
	assert(#receipts.pending() == tonumber(ctx.argument))
end, "inspect", { arguments = true })`)
	ids := r.Manifest().Resources
	if len(ids) != 2 {
		t.Fatalf("batch reserved %d resources, want 2", len(ids))
	}
	if err := r.Activate(ids); err != nil {
		t.Fatal(err)
	}
	for _, accepted := range []bool{false, true} {
		result := submitManagerCommand(t, r, "cancel", "")
		if result.Err != nil || result.Manifest == nil || len(result.Effects) != len(ids) {
			t.Fatalf("batch cleanup: %+v", result)
		}
		releases := make(map[string]bool)
		for _, effect := range result.Effects {
			if effect.Name != "resource.release" || releases[effect.Argument] {
				t.Fatalf("invalid batch cleanup: %+v", result.Effects)
			}
			releases[effect.Argument] = true
		}
		for _, id := range ids {
			if !releases[id] {
				t.Fatalf("batch omitted resource %s", id)
			}
			if status, err := r.services.Status(id, "config"); err != nil || status["state"] != "running" {
				t.Fatalf("batch cleanup ran before publication: %+v, %v", status, err)
			}
		}
		if err := r.Acknowledge(result.Revision, accepted); err != nil {
			t.Fatal(err)
		}
		if !accepted {
			managerCommand(t, r, "inspect", "2")
			continue
		}
		r.DiscardResources(ids)
		managerCommand(t, r, "inspect", "0")
		for _, id := range ids {
			if _, err := r.services.Status(id, "config"); err == nil {
				t.Fatalf("batch retained resource %s", id)
			}
		}
	}
}
