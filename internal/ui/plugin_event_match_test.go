package ui

import (
	"fmt"
	"strings"
	"testing"

	tea "github.com/charmbracelet/bubbletea"
)

// event metadata stays separate from payloads and must be passed explicitly after scheduling.
func TestLuaEventMatchSurvivesExplicitReplayWithoutInheritance(t *testing.T) {
	for _, method := range []string{"emit", "dispatch"} {
		for _, subject := range []string{"nil", `""`, `"review/α"`} {
			t.Run(method+"/"+subject, func(t *testing.T) {
				a := pluginFixture(t, fmt.Sprintf(`local expected = %s
local nested = false
local final = wraith.events.on("test.final", function(ctx)
	assert(nested and ctx.match == expected)
	assert(ctx.data.match == "payload" and ctx.data.value == "original")
	wraith.notify("complete")
end)
wraith.events.on("test.nested", function(ctx)
	assert(ctx.match == nil and ctx.data == "scalar payload")
	nested = true
end)
local original = wraith.events.on("test.original", function(ctx)
	assert(ctx.match == expected and ctx.data.match == "payload")
	local captured = ctx.match
	wraith.events.emit("test.nested", "scalar payload")
	wraith.schedule(function(later)
		assert(later.match == nil)
		wraith.events.dispatch("test.final", ctx.data, { listeners = { final }, match = captured })
	end)
end)
wraith.commands.create("start", function()
	local data = { match = "payload", value = "original" }
	local options = { match = expected }
	if %q == "dispatch" then
		options.listeners = { original }
		wraith.events.dispatch("test.original", data, options)
	else
		wraith.events.emit("test.original", data, options)
	end
	data.value, options.match = "changed", "changed"
end)
`, subject, method))
				runScheduledProgram(t, a, a.runCommand("start"))
				if diagnostics := a.plugins.Diagnostics(); len(diagnostics) != 0 {
					t.Fatalf("event observer failed: %v", diagnostics)
				}
			})
		}
	}
}

// matched events follow the same publication and stale-workspace boundary as other effects.
func TestLuaEventMatchRequiresAcceptedPublication(t *testing.T) {
	for _, stale := range []bool{false, true} {
		t.Run(fmt.Sprint(stale), func(t *testing.T) {
			a := pluginFixture(t, `local delivered = 0
wraith.commands.create("start", function()
	wraith.events.on("test.published", function(ctx)
		assert(ctx.match == "accepted")
		delivered = delivered + 1
		wraith.notify("complete")
	end)
	wraith.events.emit("test.published", {}, { match = "accepted" })
end)
wraith.commands.create("verify", function()
	assert(delivered == 0 and #wraith.events.listeners("test.published") == 0)
	wraith.notify("complete")
end)
`)
			result := a.runCommand("start")().(pluginResultMsg)
			if result.Result.Err != nil || result.Result.Manifest == nil {
				t.Fatalf("missing candidate publication: %+v", result.Result)
			}
			if stale {
				a.Prompt.Set("new draft")
			}
			_, next := a.Update(result)
			if !stale {
				runScheduledProgram(t, a, next)
				return
			}
			if next != nil || !strings.Contains(a.notice, "discarded after workspace changed") {
				t.Fatalf("stale matched event was accepted: %s", a.notice)
			}
			runScheduledProgram(t, a, a.runCommand("verify"))
		})
	}
}

// unloading an event producer invalidates its pending effects without broadcasting their payload.
func TestLuaEventMatchCannotOutliveItsOwner(t *testing.T) {
	a := pluginFixture(t, `local delivered = 0
wraith.events.on("test.retired", function()
	delivered = delivered + 1
end)
package.preload.subject_owner = function()
	return {
		setup = function()
			wraith.commands.create("produce", function()
				wraith.events.emit("test.retired", {}, { match = "retired" })
			end)
		end,
	}
end
wraith.plugins.load("subject_owner")
wraith.commands.create("retire", function()
	wraith.plugins.unload("subject_owner")
end)
wraith.commands.create("verify", function()
	assert(delivered == 0)
	wraith.notify("complete")
end)
`)
	result := a.runCommand("produce")().(pluginResultMsg)
	if result.Result.Err != nil || len(result.Result.Effects) != 1 || result.Result.Effects[0].Match == nil {
		t.Fatalf("missing matched owner effect: %+v", result.Result)
	}
	a.Update(a.runCommand("retire")())
	_, next := a.Update(result)
	if next != nil || !strings.Contains(a.notice, "discarded after its plugin unloaded") {
		t.Fatalf("retired owner delivered matched event: %s", a.notice)
	}
	runScheduledProgram(t, a, a.runCommand("verify"))
}

// native events and ready catchup do not infer subjects from the workspace or their triggering callback.
func TestLuaNativeEventsAndReadyReplayHaveNoMatch(t *testing.T) {
	a := pluginFixture(t, `local ready = 0
wraith.events.on("ready", function(ctx)
	assert(ctx.match == nil)
	ready = ready + 1
end)
wraith.events.on("window_changed", function(ctx)
	assert(ctx.match == nil and ctx.session.directory ~= "")
	assert(#wraith.windows.list() == 2)
	wraith.events.emit("test.activate", nil, { match = "explicit" })
end)
wraith.events.on("test.activate", function(ctx)
	assert(ctx.match == "explicit" and ready == 1)
	local id = wraith.events.on("ready", function(replayed)
		assert(replayed.match == nil and replayed.data == nil and ready == 1)
		wraith.notify("complete")
	end)
	wraith.events.replay_ready({ id })
end)
`)
	a.Prompt.Set("not a match subject")
	a.Update(a.callPlugin("", "ready", "")())
	a.width, a.height, a.focus = 120, 40, "chat"
	a.key(tea.KeyMsg{Type: tea.KeyCtrlW})
	_, next := a.Update(key("v"))
	if next == nil {
		t.Fatal("native window event was not queued")
	}
	runScheduledProgram(t, a, next)
	if diagnostics := a.plugins.Diagnostics(); len(diagnostics) != 0 {
		t.Fatalf("native event or ready replay failed: %v", diagnostics)
	}
}
