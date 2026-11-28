package plugin

import (
	"slices"
	"testing"
)

// TestPublicModuleMetadataObservesEventPublication reads staged receipts without retaining rejected changes.
func TestPublicModuleMetadataObservesEventPublication(t *testing.T) {
	for _, accepted := range []bool{false, true} {
		t.Run(map[bool]string{false: "rejected", true: "accepted"}[accepted], func(t *testing.T) {
			r := openTestRuntime(t, `
assert(wraith.capabilities.metadata_event_listeners)
local listeners=wraith.events.listeners
local id=wraith.events.on("test.pending",function() error("metadata dispatched a listener") end)
local expected=true
package.preload.probe=function() return true end
wraith.modules.provider(function(name)
 if name~="probe" then return end
 local current=listeners("test.pending")
 assert(#current==(expected and 1 or 0))
 if expected then assert(current[1]==id) end
 current[1]="forged"
 local fresh=listeners("test.pending")
 assert(#fresh==(expected and 1 or 0) and fresh[1]~="forged")
end)
local function probe()
 package.loaded.probe=nil
 local child=coroutine.create(function() assert(require("probe")) end)
 local ok,err=coroutine.resume(child); assert(ok,err)
end
probe()
wraith.commands.create("remove",function()
 wraith.events.off(id)
 expected=false
 probe()
end)
wraith.commands.create("check",function(ctx)
 expected=not ctx.accepted
 probe()
end)
`)
			manifest := r.Manifest()
			commands := map[string]string{}
			for _, command := range manifest.Commands {
				commands[command.Name] = command.Callback
			}
			pending, err := r.Submit(commands["remove"], "", nil, manifest.Config)
			if err != nil {
				t.Fatal(err)
			}
			change := receiveResult(t, pending)
			if change.Err != nil || change.Manifest == nil || len(change.Effects) != 0 {
				t.Fatalf("receipt removal: %+v", change)
			}
			if err := r.Acknowledge(change.Revision, accepted); err != nil {
				t.Fatal(err)
			}

			pending, err = r.Submit(commands["check"], "", map[string]any{"accepted": accepted}, manifest.Config)
			if err != nil {
				t.Fatal(err)
			}
			result := receiveResult(t, pending)
			if result.Err != nil || result.Manifest != nil || len(result.Effects) != 0 {
				t.Fatalf("metadata changed host state or read a rejected receipt: %+v", result)
			}
		})
	}
}

// TestModuleMetadataEventMutationsStayProhibited rejects caught mutations through captured functions.
func TestModuleMetadataEventMutationsStayProhibited(t *testing.T) {
	for _, operation := range []string{
		`add("test.pending",function() end)`,
		`remove(id)`,
		`dispatch_event("test.pending",{}, {listeners={id}})`,
		`emit("test.pending",{})`,
	} {
		t.Run(operation, func(t *testing.T) {
			e := moduleResolutionFixture(t)
			if err := e.L.DoString(`
local add,remove=wraith.events.on,wraith.events.off
local dispatch_event,emit=wraith.events.dispatch,wraith.events.emit
local id=add("test.pending",function() error("unexpected dispatch") end)
wraith.modules.provider(function()
 assert(wraith.events.listeners("test.pending")[1]==id)
 assert(not pcall(function() ` + operation + ` end))
end)
`); err != nil {
				t.Fatal(err)
			}
			before := slices.Clone(e.events["test.pending"])
			if _, err := e.resolveModuleProvider(e.L, "probe"); err == nil {
				t.Fatal("caught mutation escaped the metadata guard")
			}
			if !slices.Equal(before, e.events["test.pending"]) || len(e.effects) != 0 {
				t.Fatal("prohibited mutation changed listeners or queued effects")
			}
		})
	}
}

// TestModuleMetadataEventReadsRemainUnavailableInPureHooks preserves captured function guards.
func TestModuleMetadataEventReadsRemainUnavailableInPureHooks(t *testing.T) {
	e := moduleResolutionFixture(t)
	if err := e.L.DoString(`captured=wraith.events.listeners`); err != nil {
		t.Fatal(err)
	}
	e.pureHook = true
	if err := e.L.DoString(`assert(not pcall(captured,"test.pending"))`); err != nil || e.hookViolation == nil {
		t.Fatal("captured listener query escaped the pure hook guard", err)
	}
	e.pureHook = false
}
