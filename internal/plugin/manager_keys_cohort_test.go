package plugin

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// shared keys preserve the first nil rhs and retry only the remaining rejected activation.
func TestManagerKeysLoadRemainingMembersBeforeSetupDispatch(t *testing.T) {
	for _, failure := range []string{"setup", "publication"} {
		t.Run(failure, func(t *testing.T) {
			first, second := t.TempDir(), t.TempDir()
			files := map[string]string{
				filepath.Join(first, "first.lua"): `return {
	setup = function()
		first_runs = first_runs + 1
		wraith.keymap.set("chat.normal", "z", function(ctx)
			assert(wraith.plugins.state("wraith.manager.package.second.active") == "loaded")
			wraith.notify("first:" .. ctx.input.count)
		end)
	end,
}`,
				filepath.Join(second, "second.lua"): `return {
	setup = function()
		second_runs = second_runs + 1
		wraith.commands.create("second-owned", function() end)
		if fail_setup then
			error("cohort setup failed")
		end
	end,
}`,
			}
			for path, source := range files {
				if err := os.WriteFile(path, []byte(source), 0o600); err != nil {
					t.Fatal(err)
				}
			}
			r := openManagerRuntime(t, fmt.Sprintf(`local manager = require("shroud")
first_runs, second_runs, fail_setup = 0, 0, %t
manager.setup({
	{ name = "first", main = "first", dir = %q, opts = {}, keys = { { "z", mode = "chat.normal" } } },
	{
		name = "second",
		main = "second",
		dir = %q,
		opts = {},
		keys = {
			{
				"z",
				function()
					error("later explicit rhs was promoted")
				end,
				mode = "chat.normal",
			},
		},
	},
})

wraith.commands.create("prepare", function()
	manager.load("first")
end)
wraith.commands.create("inspect", function()
	assert(first_runs == 1 and second_runs == 1)
	assert(wraith.plugins.state("wraith.manager.package.first.active") == "loaded")
	assert(wraith.plugins.state("wraith.manager.package.second.active") == nil)
	fail_setup = false
end)
wraith.commands.create("check", function()
	assert(first_runs == 1 and second_runs == 2)
	for _, row in ipairs(manager.status().packages) do
		assert(row.loaded)
	end
end)`, failure == "setup", first, second))
			managerCommand(t, r, "prepare", "")
			placeholder := managerKeyAction(t, r)
			attempt := submitManagerKey(t, r)
			if failure == "setup" {
				if attempt.Err == nil || !strings.Contains(attempt.Err.Error(), "cohort setup failed") || attempt.Manifest != nil || len(attempt.Effects) != 0 {
					t.Fatalf("failed cohort published a replay: %+v", attempt)
				}
			} else {
				acceptManagerKey(t, r, attempt, false)
			}
			if managerKeyAction(t, r) != placeholder {
				t.Fatal("failed remaining member removed the cohort placeholder")
			}
			for _, command := range r.Manifest().Commands {
				if command.Name == "second-owned" {
					t.Fatal("failed remaining member retained its command")
				}
			}
			managerCommand(t, r, "inspect", "")

			acceptManagerKey(t, r, submitManagerKey(t, r), true)
			managerCommand(t, r, "check", "")
			result := submitManagerKey(t, r)
			if result.Err != nil || len(result.Effects) != 1 || result.Effects[0].Argument != "first:7" {
				t.Fatalf("first nil rhs did not preserve the setup mapping: %+v", result)
			}
		})
	}
}

// contributor order chooses the fallback independently of dependency activation order.
func TestManagerKeysKeepFallbackDeclarationOrder(t *testing.T) {
	first, second := t.TempDir(), t.TempDir()
	for name, directory := range map[string]string{"first": first, "second": second} {
		source := fmt.Sprintf(`return {
	setup = function()
		trace[#trace + 1] = %q
	end,
}`, name)
		if err := os.WriteFile(filepath.Join(directory, name+".lua"), []byte(source), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	r := openManagerRuntime(t, fmt.Sprintf(`local manager = require("shroud")
trace = {}
manager.setup({
	{
		name = "first",
		main = "first",
		dir = %q,
		opts = {},
		dependencies = { "second" },
		keys = {
			{
				"z",
				function()
					assert(table.concat(trace, ",") == "second,first")
					wraith.notify("first contributor")
				end,
				mode = "chat.normal",
			},
		},
	},
	{
		name = "second",
		main = "second",
		dir = %q,
		opts = {},
		keys = {
			{
				"z",
				function()
					error("dependency order replaced the fallback")
				end,
				mode = "chat.normal",
			},
		},
	},
})`, first, second))
	acceptManagerKey(t, r, submitManagerKey(t, r), true)
	result := submitManagerKey(t, r)
	if result.Err != nil || len(result.Effects) != 1 || result.Effects[0].Argument != "first contributor" {
		t.Fatalf("cohort selected the wrong contributor: %+v", result)
	}
}
