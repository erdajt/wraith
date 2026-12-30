package plugin

import (
	"fmt"
	"slices"
	"testing"
)

// TestManagerPatternReplayPreservesSubjectAndListenerCohort activates real packages and replays only their new
// listeners.
func TestManagerPatternReplayPreservesSubjectAndListenerCohort(t *testing.T) {
	for _, test := range []struct {
		name, declaration string
		subject           *string
		loads             bool
	}{
		{"matching", `"test.pattern src/*"`, new("src/main.go"), true},
		{"generated", `function() return { event = "test.pattern", pattern = "src/*" } end`, new("src/main.go"), true},
		{"empty", `"test.pattern "`, new(""), true},
		{"absent", `"test.pattern *"`, nil, false},
		{"exact", `"test.pattern"`, nil, true},
		{"exact_subject", `"test.pattern"`, new("original-subject"), true},
	} {
		t.Run(test.name, func(t *testing.T) {
			r := openManagerRuntime(t, managerLocalStore+fmt.Sprintf(`local manager = require("shroud")
wraith.events.on("test.pattern", function()
	wraith.notify("existing")
end)
for _, name in ipairs({ "first", "dependency", "unrelated" }) do
	package.preload[name] = function()
		return {
			setup = function()
				wraith.events.on("test.pattern", function(ctx)
					assert(ctx.data.value == "original")
					wraith.notify(name .. ":" .. (ctx.match == nil and "absent" or ctx.match))
				end)
			end,
		}
	end
end
manager.setup({
	{
		name = "first",
		main = "first",
		dir = "/tmp/first",
		opts = {},
		event = %s,
		dependencies = { { name = "dependency", main = "dependency", dir = "/tmp/dependency", opts = {}, lazy = true } },
	},
	{ name = "unrelated", main = "unrelated", dir = "/tmp/unrelated", opts = {}, lazy = true },
})
wraith.commands.create("late", function()
	manager.load("unrelated")
end)
wraith.commands.create("pending", function(ctx)
	assert(manager.status().pending_actions == tonumber(ctx.argument))
end, "pending", { arguments = true })`, test.declaration))
			observed := submitPatternEvent(t, r, test.subject, map[string]any{"value": "original"})
			if observed.Err != nil || len(r.Diagnostics()) != 0 || len(observed.Effects) == 0 || observed.Effects[0].Argument != "existing" {
				t.Fatalf("original listener delivery failed: %+v, diagnostics: %v", observed, r.Diagnostics())
			}
			if !test.loads {
				if len(observed.Effects) != 1 {
					t.Fatalf("absent subject activated a patterned package: %+v", observed)
				}
				managerCommand(t, r, "pending", "0")
				return
			}
			observed.Effects = observed.Effects[1:]
			acceptPatternResult(t, r, observed)
			managerCommand(t, r, "late", "")
			current := map[string]any{"target": "original", "session": map[string]any{"id": "session"}, "match": "different"}
			var activated Result
			if observed.Effects[0].Name == "resource.activate" {
				managerCommand(t, r, "pending", "1")
				activated = completePatternEvent(t, r, current)
			} else {
				pending, err := r.Submit(observed.Effects[0].Argument, "", current, r.Manifest().Config)
				if err != nil {
					t.Fatal(err)
				}
				activated = receiveResult(t, pending)
			}
			acceptPatternResult(t, r, activated)
			var replay *Effect
			for index := range activated.Effects {
				if activated.Effects[index].Name == "event.dispatch" {
					replay = &activated.Effects[index]
				}
			}
			if replay == nil || (replay.Match == nil) != (test.subject == nil) || replay.Match != nil && *replay.Match != *test.subject {
				t.Fatalf("original subject missing from replay: %+v", activated)
			}
			delivery := replay.Data.(EventDelivery)
			snapshot := map[string]any{"data": delivery.Data}
			if replay.Match != nil {
				snapshot["match"] = *replay.Match
			}
			pending, err := r.SubmitEvent(replay.Argument, delivery.Listeners, snapshot, r.Manifest().Config, "")
			if err != nil {
				t.Fatal(err)
			}
			result := receiveResult(t, pending)
			var notices []string
			for _, effect := range result.Effects {
				notices = append(notices, effect.Argument)
			}
			value := "absent"
			if test.subject != nil {
				value = *test.subject
			}
			if result.Err != nil || !slices.Equal(notices, []string{"dependency:" + value, "first:" + value}) {
				t.Fatalf("replay duplicated or lost a listener: %+v", result)
			}
			managerCommand(t, r, "pending", "0")
		})
	}
}
