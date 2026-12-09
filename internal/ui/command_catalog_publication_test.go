package ui

import (
	"fmt"
	"reflect"
	"testing"

	"github.com/erdajt/wraith/internal/plugin"
)

// TestCatalogPublicationMovesConsumerViewsTogether installs canonical metadata only after the UI accepts its revision.
func TestCatalogPublicationMovesConsumerViewsTogether(t *testing.T) {
	for _, accepted := range []bool{false, true} {
		t.Run(fmt.Sprint(accepted), func(t *testing.T) {
			a := pluginFixture(t, `
wraith.commands.create("probe", function()
	wraith.notify("original")
end, "original", { bang = true })
wraith.commands.create("change", function()
	wraith.commands.create("probe", function()
		wraith.notify("changed")
	end, "changed", { replace = true, arguments = true })
end)
`)
			original, _, err := a.resolvePluginCommand("probe")
			if err != nil {
				t.Fatal(err)
			}
			cmd := a.runAction("command.change", "")
			if cmd == nil {
				t.Fatal("canonical replacement was not queued")
			}
			message := cmd().(pluginResultMsg)
			if message.Result.Err != nil || message.Result.Manifest == nil {
				t.Fatalf("replacement failed to stage: %+v", message.Result)
			}
			staged, _ := message.Result.Manifest.LookupCommand("probe")
			if current, _, err := a.resolvePluginCommand("probe"); err != nil || !reflect.DeepEqual(current, original) || a.pluginCommands("probe")[0].Description != "original" || a.actions["command.probe"].description != "original" {
				t.Fatal("staged replacement escaped into consumer views")
			}
			if !accepted {
				a.Prompt.Set("new input")
			}
			a.Update(message)
			want, text := original, "original"
			if accepted {
				want, text = staged, "changed"
			}
			current, _, err := a.resolvePluginCommand("probe")
			choices := a.pluginCommands("probe")
			if err != nil || !reflect.DeepEqual(current, want) || len(choices) != 1 || choices[0].Description != text || choices[0].NeedsArgument != accepted || a.actions["command.probe"].description != text {
				t.Fatalf("consumer views diverged after publication: %+v, %+v, %s", current, choices, a.notice)
			}
			if _, bang, err := a.resolvePluginCommand("probe!"); accepted && err == nil || !accepted && (err != nil || !bang) {
				t.Fatal("bang admission did not follow accepted metadata")
			}
			cmd = a.runAction("command.probe", "")
			if cmd == nil {
				t.Fatal("accepted probe action was not queued")
			}
			a.Update(cmd())
			if a.notice != text {
				t.Fatalf("accepted action dispatched a different definition: %s", a.notice)
			}
		})
	}
}

// TestNativeHelpAliasesBypassPluginOverride preserves exact native help identity across textual and typed actions.
func TestNativeHelpAliasesBypassPluginOverride(t *testing.T) {
	for _, name := range []string{"h", "?"} {
		for _, route := range []string{"text", "action", "typed"} {
			t.Run(name+"/"+route, func(t *testing.T) {
				a := pluginFixture(t, `
wraith.commands.create("help", function()
	error("native alias reached plugin override")
end, "override", { replace = true })
`)
				a.busy = true
				entry, _, err := a.resolvePluginCommand(name)
				if err != nil || entry.Binding.Kind != "native" {
					t.Fatalf("native help alias was replaced: %+v, %v", entry, err)
				}
				switch route {
				case "text":
					if cmd := a.runCommand(":" + name); cmd != nil {
						t.Fatal("native help unexpectedly queued a callback")
					}
				case "action":
					if cmd := a.runAction("command."+name, ""); cmd != nil {
						t.Fatal("native help action unexpectedly queued a callback")
					}
				case "typed":
					call := plugin.CommandCall{Binding: entry.Binding, TypedName: name, Origin: "action", SourceOrigin: "action"}
					if cmd, _, admitted := a.executePluginCommand(plugin.Effect{Name: "command.execute", Data: call}); cmd != nil || !admitted {
						t.Fatalf("native help effect was not admitted: %s", a.notice)
					}
				}
				if a.popup == nil || a.popup.Kind != "help" || len(a.Session.Messages) != 0 {
					t.Fatalf("native help alias did not open reference: %s", a.notice)
				}
				if route != "text" && len(a.inputHistory) != 0 {
					t.Fatal("programmatic native help fabricated input history")
				}
			})
		}
	}
}

// TestCatalogChildCallbackCompletesBeforeParentContinuation preserves effect ordering through exact canonical actions.
func TestCatalogChildCallbackCompletesBeforeParentContinuation(t *testing.T) {
	a := pluginFixture(t, `
wraith.commands.create("child", function()
	wraith.prompt.set("child")
end)
wraith.commands.create("parent", function()
	wraith.action("command.child")
	wraith.prompt.set("parent after child")
	wraith.notify("complete")
end)
`)
	runScheduledProgram(t, a, a.runAction("command.parent", ""))
	if a.Prompt.String() != "parent after child" || a.notice != "complete" {
		t.Fatalf("parent continuation raced child command: %q; %s", a.Prompt.String(), a.notice)
	}
}
