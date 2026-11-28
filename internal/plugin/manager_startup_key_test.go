package plugin

import (
	"fmt"
	"path/filepath"
	"strings"
	"testing"
)

// TestManagerStartupKeyRetainsSessionThroughReplay checks installation receipts before mapped replay.
func TestManagerStartupKeyRetainsSessionThroughReplay(t *testing.T) {
	for _, session := range []string{"original", "changed"} {
		t.Run(session, func(t *testing.T) {
			directory := t.TempDir()
			plugin, _ := managerGitFixture(t)
			r := openManagerRuntime(t, fmt.Sprintf(`local manager = require("shroud")

manager.setup({
	{
		name = "app",
		url = %q,
		main = "plugin",
		keys = {
			{
				"z",
				function(ctx)
					wraith.notify("key:" .. ctx.input.count .. ":" .. ctx.session.id)
				end,
			},
		},
	},
}, { storage = { root = %q, lockfile = %q } })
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

			context := map[string]any{
				"target":  strings.Repeat("a", 64),
				"session": map[string]any{"id": "original"},
				"input":   map[string]any{"mode": "chat.normal", "count": "7"},
			}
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
			var completed *Result
			for step := 0; completed == nil && step < 1024; step++ {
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
					if session == "changed" && strings.Contains(result.Err.Error(), "session changed") {
						completed = &result
						break
					}
					t.Fatal(result.Err)
				}
				if result.Manifest != nil {
					if err := r.Acknowledge(result.Revision, true); err != nil {
						t.Fatal(err)
					}
				}
				for _, effect := range result.Effects {
					if effect.Name == "keymap.replay" {
						completed = &result
						continue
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
						if effect.Argument == "shroud.install.pending" {
							context["session"] = map[string]any{"id": session}
						}
						snapshot := map[string]any{"target": context["target"], "session": context["session"], "data": delivery.Data}
						pending, err = r.SubmitEvent(effect.Argument, delivery.Listeners, snapshot, r.Manifest().Config, "")
					default:
						t.Fatalf("key ran before mapped replay or emitted an unexpected effect: %+v", effect)
					}
					if err != nil {
						t.Fatal(err)
					}
					results = append(results, receiveResult(t, pending))
				}
			}
			if completed == nil {
				t.Fatal("queued key did not reach its replay receipt")
			}
			if session == "changed" {
				if completed.Err == nil || completed.Manifest != nil || len(completed.Effects) != 0 {
					t.Fatalf("queued key entered another session: %+v", completed)
				}
				return
			}

			if completed.Err != nil || completed.Manifest == nil || len(completed.Effects) != 1 {
				t.Fatalf("queued key did not publish one mapped replay: %+v", completed)
			}
			effect := completed.Effects[0]
			replay, ok := effect.Data.(KeyReplay)
			if effect.Name != "keymap.replay" || effect.Argument != "z" || !ok || replay.Target != context["target"] || replay.Session != "original" || replay.Mode != "chat.normal" {
				t.Fatalf("queued key lost its original input receipt: %+v", effect)
			}
		})
	}
}
