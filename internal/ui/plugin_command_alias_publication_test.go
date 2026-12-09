package ui

import (
	"fmt"
	"reflect"
	"testing"
)

// TestPublicAliasPublicationMovesAllConsumers publishes claim-only replacement after input ownership is checked.
func TestPublicAliasPublicationMovesAllConsumers(t *testing.T) {
	for _, accepted := range []bool{false, true} {
		t.Run(fmt.Sprint(accepted), func(t *testing.T) {
			a := pluginFixture(t, `
wraith.commands.create("probe", function()
	wraith.notify("original")
end, "original", { aliases = { "Probe" }, bang = true })
wraith.commands.create("change", function()
	wraith.commands.create("other", function()
		wraith.notify("changed")
	end, "changed", { aliases = { "Probe" }, replace = true, arguments = true })
end)
`)
			original, _, err := a.resolvePluginCommand("Probe")
			if err != nil {
				t.Fatal(err)
			}
			message := a.runAction("command.change", "")().(pluginResultMsg)
			if message.Result.Err != nil || message.Result.Manifest == nil {
				t.Fatalf("claim replacement failed: %+v", message.Result)
			}
			staged, ok := message.Result.Manifest.LookupCommand("Probe")
			if !ok || staged.Binding.Name != "other" {
				t.Fatal("replacement did not stage another canonical destination")
			}
			if current, _, err := a.resolvePluginCommand("Probe"); err != nil || !reflect.DeepEqual(current, original) || a.pluginCommands("Probe")[0].Description != "original" || a.actions["command.Probe"].description != "original" {
				t.Fatal("unaccepted alias escaped into consumer views")
			}
			if !accepted {
				a.Prompt.Set("new input")
			}
			a.Update(message)
			want, description := original, "original"
			if accepted {
				want, description = staged, "changed"
			}
			current, _, err := a.resolvePluginCommand("Probe")
			choices := a.pluginCommands("Probe")
			if err != nil || !reflect.DeepEqual(current, want) || len(choices) != 1 || choices[0].Description != description || a.actions["command.Probe"].description != description {
				t.Fatalf("alias consumers disagree after publication: %+v; %+v", current, choices)
			}
			a.Update(a.runAction("command.Probe", "")())
			if a.notice != description {
				t.Fatalf("alias executed the wrong accepted destination: %s", a.notice)
			}
			a.Update(a.runAction("command.probe", "")())
			if a.notice != "original" {
				t.Fatal("alias theft replaced the still-visible canonical callback")
			}
		})
	}
}
