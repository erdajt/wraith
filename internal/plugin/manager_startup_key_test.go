package plugin

import (
	"fmt"
	"path/filepath"
	"strings"
	"testing"
)

// TestManagerStartupKeyRetainsSessionThroughDeferredActivation guards both hops of queued key delivery.
func TestManagerStartupKeyRetainsSessionThroughDeferredActivation(t *testing.T) {
	for _, session := range []string{"original", "changed"} {
		t.Run(session, func(t *testing.T) {
			directory := t.TempDir()
			plugin, _ := managerGitFixture(t)
			r := openManagerRuntime(t, fmt.Sprintf(`local manager = require("shroud")

manager.setup(
	{
		{
			name = "app",
			url = %q,
			main = "plugin",
			keys = { {
				"z",
				function(ctx)
					wraith.notify("key:" .. ctx.count .. ":" .. ctx.session.id)
				end,
			} },
		},
	},
	{ storage = { root = %q, lockfile = %q } }
)
assert(manager.status().starting)
`, plugin, filepath.Join(directory, "packages"), filepath.Join(directory, "lock.json")))
			var key string
			for _, binding := range r.Manifest().Config.Keymaps {
				if binding.Mode == "chat.normal" && binding.Keys == "z" {
					key = binding.Action
				}
			}
			if key == "" {
				t.Fatal("missing early key placeholder")
			}

			context := map[string]any{"target": "same-window", "session": map[string]any{"id": "original"}, "count": 7}
			pending, err := r.Submit(key, "", context, r.Manifest().Config)
			if err != nil {
				t.Fatal(err)
			}
			queued := receiveResult(t, pending)
			if queued.Err != nil || queued.Manifest == nil {
				t.Fatalf("early key did not retain intent: %+v", queued)
			}
			if err := r.Acknowledge(queued.Revision, true); err != nil {
				t.Fatal(err)
			}
			results := []Result{submitManagerCommand(t, r, "packages.retry", "")}
			deferred := ""
			for step := 0; deferred == "" && step < 1024; step++ {
				if len(results) == 0 {
					event := receiveResource(t, r)
					if !r.ResourceValid(event) {
						continue
					}
					pending, err := r.SubmitResource(event, context, r.Manifest().Config)
					if err != nil {
						t.Fatal(err)
					}
					results = append(results, receiveResult(t, pending))
				}
				result := results[0]
				results = results[1:]
				if result.Err != nil {
					t.Fatal(result.Err)
				}
				if result.Manifest != nil {
					if err := r.Acknowledge(result.Revision, true); err != nil {
						t.Fatal(err)
					}
				}
				for _, effect := range result.Effects {
					if effect.Name == "schedule.callback" && strings.HasPrefix(effect.Owner, "plugin:wraith.manager.package.app.active:") {
						deferred = effect.Argument
						break
					}

					switch effect.Name {
					case "resource.activate":
						if err := r.Activate([]string{effect.Argument}); err != nil {
							t.Fatal(err)
						}
						continue
					case "resource.release":
						r.DiscardResources([]string{effect.Argument})
						continue
					case "schedule.callback":
						pending, err = r.Submit(effect.Argument, "", context, r.Manifest().Config)
					case "event.dispatch":
						delivery := effect.Data.(EventDelivery)
						snapshot := map[string]any{"target": context["target"], "session": context["session"], "data": delivery.Data}
						pending, err = r.SubmitEvent(effect.Argument, delivery.Listeners, snapshot, r.Manifest().Config, "")
					default:
						t.Fatalf("key ran before deferred activation or emitted an unexpected effect: %+v", effect)
					}
					if err != nil {
						t.Fatal(err)
					}
					results = append(results, receiveResult(t, pending))
				}
			}
			if deferred == "" {
				t.Fatal("queued key did not reach deferred activation")
			}

			context["session"] = map[string]any{"id": session}
			pending, err = r.Submit(deferred, "", context, r.Manifest().Config)
			if err != nil {
				t.Fatal(err)
			}
			result := receiveResult(t, pending)
			if session == "changed" {
				if result.Err == nil || !strings.Contains(result.Err.Error(), "session changed") || result.Manifest != nil || len(result.Effects) != 0 {
					t.Fatalf("deferred key entered another session: %+v", result)
				}
			} else if result.Err != nil || result.Manifest != nil || len(result.Effects) != 1 || result.Effects[0].Argument != "key:7:original" {
				t.Fatalf("deferred key lost its original context: %+v", result)
			}
		})
	}
}
