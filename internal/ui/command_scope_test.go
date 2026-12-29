package ui

import (
	"strings"
	"testing"

	tea "github.com/charmbracelet/bubbletea"
)

// TestAPackageSaysWhereItsCommandBelongs refuses one of the user's own conversation beside an agent and keeps the typed
// line, runs the other there, and saves nothing that was typed after a private one, whatever name was used.
func TestAPackageSaysWhereItsCommandBelongs(t *testing.T) {
	a := pluginFixture(t, `
wraith.commands.create("mine", function(ctx) wraith.notify("mine " .. ctx.argument) end, "", { arguments = true, scope = "own", private = true, aliases = { "Me" } })
wraith.commands.create("any", function(ctx) wraith.notify("any " .. ctx.argument) end, "", { arguments = true, scope = "shown" })
wraith.commands.create("relay", function() wraith.commands.run("Me", { argument = "secret" }) end, "", { scope = "shown" })
wraith.keymap.set("prompt.normal", "Z", "command.mine", "")
local mine, any = wraith.commands.get("Me"), wraith.commands.get("any")
assert(mine.scope == "own" and mine.private and any.scope == "shown" and not any.private)
assert(not pcall(wraith.commands.create, "odd", function() end, "", { scope = "agent" }))`)
	typed := func(line string) string {
		a.notice = ""
		a.Prompt.Set(line)
		if cmd := a.submit(); cmd != nil {
			a.Update(cmd())
		}
		return a.notice
	}

	for _, line := range []string{"/mine secret", "/Me secret", "/any open"} {
		if got := typed(line); !strings.Contains(got, strings.Fields(line)[1]) {
			t.Fatalf("%s: %s", line, got)
		}
	}
	saved, err := a.Store.Inputs(a.Directory)
	if err != nil || len(saved) != 1 || saved[0] != "/any open" {
		t.Fatalf("saved %q: %v", saved, err)
	}

	replies(a, func(string) string { return "found" })
	agent := begin(t, a, conversationSpec{Prompt: "look", Label: "scout"})
	ended(t, a, agent)
	if a.runCommand("resume " + agent.Session.ID); a.home == nil {
		t.Fatalf("the agent is not on screen: %s", a.notice)
	}
	if got := typed("/Me secret"); !strings.Contains(got, "/Me belongs to your own conversation") || a.Prompt.String() != "/Me secret" {
		t.Fatalf("%s, the prompt holds %q", got, a.Prompt.String())
	}
	for how, start := range map[string]func() tea.Cmd{
		"action":  func() tea.Cmd { return a.runAction("command.mine", "secret") },
		"package": func() tea.Cmd { return a.runCommand("relay") },
		"key":     func() tea.Cmd { return presses(a, "esc", "Z") },
	} {
		a.notice = ""
		if cmd := start(); cmd != nil {
			a.Update(cmd())
		}
		if !strings.Contains(a.notice, "belongs to your own conversation") {
			t.Fatalf("%s: %s", how, a.notice)
		}
	}
	if got := typed("/any there"); got != "any there" {
		t.Fatal(got)
	}
}
