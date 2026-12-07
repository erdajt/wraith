package plugin

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// managerKeyAction finds the published mapping, including replacements after activation.
func managerKeyAction(t *testing.T, r *Runtime) string {
	t.Helper()
	for _, binding := range r.Manifest().Config.Keymaps {
		if binding.Keys == "z" && binding.Mode == "chat.normal" {
			return binding.Action
		}
	}
	t.Fatal("missing chat key z")
	return ""
}

// submitManagerKey retains a real input receipt without accepting registry changes.
func submitManagerKey(t *testing.T, r *Runtime) Result {
	t.Helper()
	ctx := map[string]any{
		"target":  strings.Repeat("ab", 32),
		"session": map[string]any{"id": "session"},
		"input":   map[string]any{"mode": "chat.normal", "count": "7"},
	}
	pending, err := r.Submit(managerKeyAction(t, r), "", ctx, r.Manifest().Config)
	if err != nil {
		t.Fatal(err)
	}
	return receiveResult(t, pending)
}

// acceptManagerKey checks that activation stages one mapped replay, never the rhs itself.
func acceptManagerKey(t *testing.T, r *Runtime, result Result, accept bool) {
	t.Helper()
	if result.Err != nil || result.Manifest == nil || len(result.Effects) != 1 {
		t.Fatalf("key activation did not stage one handoff: %+v", result)
	}
	effect := result.Effects[0]
	want := KeyReplay{Target: strings.Repeat("ab", 32), Session: "session", Mode: "chat.normal"}
	if effect.Name != "keymap.replay" || effect.Argument != "z" || effect.Data != want {
		t.Fatalf("key activation lost its receipt: %+v", effect)
	}
	if err := r.Acknowledge(result.Revision, accept); err != nil {
		t.Fatal(err)
	}
}

// the current mapping wins after accepted activation and remains owned by that activation.
func TestManagerKeysPublishBeforeFallbackOrSetupDispatch(t *testing.T) {
	for _, override := range []bool{false, true} {
		t.Run(fmt.Sprint(override), func(t *testing.T) {
			directory := t.TempDir()
			source := `return {
	setup = function(opts)
		if opts.override then
			wraith.keymap.set("chat.normal", "z", function(ctx)
				key_runs = key_runs + 1
				wraith.commands.create("key-owned-" .. key_runs, function() end)
				wraith.notify("setup:" .. ctx.input.count)
			end)
		end
	end,
}`
			if err := os.WriteFile(filepath.Join(directory, "app.lua"), []byte(source), 0o600); err != nil {
				t.Fatal(err)
			}
			r := openManagerRuntime(t, fmt.Sprintf(`local manager = require("shroud")
key_runs = 0
manager.setup({
	{
		name = "app",
		main = "app",
		dir = %q,
		opts = { override = %t },
		keys = {
			{
				"z",
				function(ctx)
					key_runs = key_runs + 1
					wraith.commands.create("key-owned-" .. key_runs, function() end)
					wraith.notify("fallback:" .. ctx.input.count)
				end,
				mode = "chat.normal",
			},
		},
	},
})

wraith.commands.create("inspect", function(ctx)
	assert(key_runs == tonumber(ctx.argument), tostring(key_runs))
end, "inspect", { arguments = true })
wraith.commands.create("remove", function()
	manager.unload_all()
	assert(not manager.status().packages[1].loaded)
end)`, directory, override))
			placeholder := managerKeyAction(t, r)
			acceptManagerKey(t, r, submitManagerKey(t, r), false)
			if got := managerKeyAction(t, r); got != placeholder {
				t.Fatal("rejected activation replaced its retryable placeholder")
			}
			managerCommand(t, r, "inspect", "0")

			acceptManagerKey(t, r, submitManagerKey(t, r), true)
			managerCommand(t, r, "inspect", "0")
			want := "fallback:7"
			if override {
				want = "setup:7"
			}
			for count := 1; count <= 2; count++ {
				result := submitManagerKey(t, r)
				if result.Err != nil || result.Manifest == nil || len(result.Effects) != 1 || result.Effects[0].Argument != want {
					t.Fatalf("published mapping dispatch: %+v", result)
				}
				if err := r.Acknowledge(result.Revision, true); err != nil {
					t.Fatal(err)
				}
				if !strings.HasPrefix(result.Effects[0].Owner, "plugin:wraith.manager.package.app.active:") {
					t.Fatalf("rhs ran under the wrong lifecycle: %+v", result.Effects[0])
				}
				managerCommand(t, r, "inspect", fmt.Sprint(count))
			}

			managerCommand(t, r, "remove", "")
			for _, command := range r.Manifest().Commands {
				if strings.HasPrefix(command.Name, "key-owned-") {
					t.Fatal("unloaded activation retained an rhs-created command")
				}
			}
			acceptManagerKey(t, r, submitManagerKey(t, r), true)
			result := submitManagerKey(t, r)
			if result.Err != nil || len(result.Effects) != 1 || result.Effects[0].Argument != want {
				t.Fatalf("rearmed mapping did not dispatch after reload: %+v", result)
			}
			if result.Manifest != nil {
				if err := r.Acknowledge(result.Revision, true); err != nil {
					t.Fatal(err)
				}
			}
			managerCommand(t, r, "inspect", "3")
		})
	}
}
