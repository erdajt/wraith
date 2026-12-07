package plugin

import (
	"fmt"
	"strings"
	"testing"
)

// TestPublicDeferredOwnershipSeparatesCreatorAndProvider applies real package retirement to delegated continuations.
func TestPublicDeferredOwnershipSeparatesCreatorAndProvider(t *testing.T) {
	for _, owner := range []string{"creator", "provider"} {
		for _, accepted := range []bool{false, true} {
			for _, queued := range []bool{false, true} {
				t.Run(fmt.Sprintf("%s/accepted=%t/queued=%t", owner, accepted, queued), func(t *testing.T) {
					r := openTestRuntime(t, `
local handle
package.preload.creator = function()
	return {
		setup = function()
			wraith.commands.create("creatorprobe", function() end)
		end,
		capture = function(id)
			handle = wraith.invocation.defer(id, function(ctx)
				wraith.notify("resumed:" .. ctx.invocation.id)
			end, {
				cleanup = function(reason)
					wraith.notify("cleanup:" .. reason)
				end,
			})
		end,
		resume = function()
			return wraith.invocation.resume(handle)
		end,
	}
end
package.preload.provider = function()
	return {
		setup = function()
			wraith.providers.register("delegated", {
				models = function() end,
				show = function() end,
				chat = function(ctx)
					wraith.plugins.call("creator", "capture", ctx.invocation.id)
				end,
			})
		end,
	}
end
wraith.plugins.load("creator")
wraith.plugins.load("provider")
wraith.commands.create("resume", function()
	wraith.notify(tostring(wraith.plugins.call("creator", "resume")))
end)
wraith.commands.create("foreign", function()
	assert(not pcall(wraith.invocation.resume, handle))
	assert(not pcall(wraith.invocation.cancel_deferred, handle))
	wraith.notify(handle)
end)
wraith.commands.create("remove", function(ctx)
	wraith.plugins.unload(ctx.argument)
end)
wraith.commands.create("reload", function()
	wraith.plugins.load("creator")
	assert(not wraith.plugins.call("creator", "resume"))
end)
`)
					original, start := beginTestInvocation(t, r, `{}`)
					decidePublicDeferred(t, r, submitPublicInvocation(t, r, start, nil), true)
					creator, ok := r.Manifest().LookupCommand("creatorprobe")
					if !ok || creator.Binding.Owner == start.Binding.Owner {
						t.Fatal("fixture did not separate creator and provider owners")
					}
					foreign := submitManagerCommand(t, r, "foreign", "")
					if foreign.Err != nil || foreign.Manifest != nil || len(foreign.Effects) != 1 || !r.InvocationValid(original.ID) {
						t.Fatalf("foreign owner reached the delegated reservation: %+v", foreign)
					}
					handle := foreign.Effects[0].Argument
					if queued {
						resume := submitManagerCommand(t, r, "resume", "")
						decidePublicDeferred(t, r, resume, true)
						if len(resume.Effects) != 2 || resume.Effects[0].Argument != handle {
							t.Fatal("delegated owner did not queue its original receipt")
						}
					}

					removal := submitManagerCommand(t, r, "remove", owner)
					if !r.InvocationValid(original.ID) || !r.Surfaces().OwnerValid(creator.Binding.Owner, creator.Binding.Lease) {
						t.Fatal("unaccepted unload retired native authority")
					}
					decidePublicDeferred(t, r, removal, accepted)
					if r.InvocationValid(original.ID) == accepted || r.Surfaces().OwnerValid(creator.Binding.Owner, creator.Binding.Lease) != (!accepted || owner == "provider") {
						t.Fatal("unload ignored separate owner lifetimes or publication")
					}
					if !accepted {
						if !queued {
							decidePublicDeferred(t, r, submitManagerCommand(t, r, "resume", ""), true)
						}
						pending, err := r.Submit(handle, "", nil, r.Manifest().Config)
						if err != nil {
							t.Fatal(err)
						}
						result := receiveResult(t, pending)
						if result.Err != nil || result.Invocation != original.ID || len(result.Effects) != 1 || result.Effects[0].Argument != "resumed:"+original.ID {
							t.Fatalf("rejected unload lost the delegated continuation: %+v", result)
						}
						return
					}
					if owner == "provider" {
						notice := receivePublicCleanup(t, r)
						result := submitPublicInvocation(t, r, notice, nil)
						if result.Err != nil || len(result.Effects) != 1 || result.Effects[0].Argument != "cleanup:released" || result.Effects[0].Owner != creator.Binding.Owner {
							t.Fatalf("provider retirement lost the live creator's cleanup: %+v", result)
						}
						return
					}

					decidePublicDeferred(t, r, submitManagerCommand(t, r, "reload", ""), true)
					replacement, ok := r.Manifest().LookupCommand("creatorprobe")
					if !ok || replacement.Binding.Owner == creator.Binding.Owner {
						t.Fatal("creator reload reused retired ownership")
					}
					notice := InvocationStart{ID: strings.Replace(handle, "lua.schedule.", "lua.cleanup.", 1), Delivery: InvocationCleanup}
					result := submitPublicInvocation(t, r, notice, nil)
					if result.Err != nil || len(result.Effects) != 0 || result.Manifest != nil {
						t.Fatal("creator reload revived its retired cleanup")
					}
				})
			}
		}
	}
}

// TestPublicDeferredCaptureDuringRuntimeSetup retains the loading package's real owner inside a live request.
func TestPublicDeferredCaptureDuringRuntimeSetup(t *testing.T) {
	r := openTestRuntime(t, `
package.preload.creator = function()
	return {
		setup = function(options)
			local handle = wraith.invocation.defer(options.id, function(ctx)
				assert(ctx.invocation.id == options.id)
				wraith.notify("resumed setup")
			end)
			wraith.commands.create("resume", function()
				assert(wraith.invocation.resume(handle))
			end)
		end,
	}
end
wraith.providers.register("runtime_setup", {
	models = function() end,
	show = function() end,
	chat = function(ctx)
		wraith.invocation.emit(ctx.invocation.id, { content = "starting" })
		wraith.plugins.load("creator", { id = ctx.invocation.id })
	end,
})
`)
	original, start := beginTestInvocation(t, r, `{}`)
	birth := submitPublicInvocation(t, r, start, nil)
	decidePublicDeferred(t, r, birth, true)
	if len(birth.Effects) != 1 || birth.Effects[0].Name != "invocation.reply" {
		t.Fatalf("runtime capture lost its streaming reply: %+v", birth)
	}
	reply, ok := birth.Effects[0].Data.(InvocationEffect)
	if !ok || reply.ID != original.ID || reply.Kind != "emit" || string(reply.Data) != `{"content":"starting"}` {
		t.Fatalf("runtime capture changed its streaming reply: %+v", birth.Effects[0])
	}
	if err := r.CommitInvocation(reply); err != nil || !r.InvocationValid(original.ID) {
		t.Fatalf("streaming reply settled its deferred request: %v", err)
	}
	creator, ok := r.Manifest().LookupCommand("resume")
	if !ok || creator.Binding.Owner == start.Binding.Owner {
		t.Fatal("runtime setup did not establish the continuation creator")
	}
	resume := submitManagerCommand(t, r, "resume", "")
	decidePublicDeferred(t, r, resume, true)
	if len(resume.Effects) != 1 || resume.Effects[0].Name != "schedule.callback" || resume.Effects[0].Owner != creator.Binding.Owner {
		t.Fatalf("runtime setup could not resume its capture: %+v", resume)
	}
	pending, err := r.Submit(resume.Effects[0].Argument, "", nil, r.Manifest().Config)
	if err != nil {
		t.Fatal(err)
	}
	result := receiveResult(t, pending)
	if result.Err != nil || result.Invocation != original.ID || len(result.Effects) != 1 || result.Effects[0].Argument != "resumed setup" || result.Effects[0].Owner != creator.Binding.Owner {
		t.Fatalf("runtime setup capture lost its original identity: %+v", result)
	}
}
