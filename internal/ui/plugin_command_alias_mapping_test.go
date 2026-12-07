package ui

import (
	"fmt"
	"testing"

	tea "github.com/charmbracelet/bubbletea"
)

// TestPublicAliasMappingRetiresWithDestination preserves the mapper's buffer and unrelated native mappings.
func TestPublicAliasMappingRetiresWithDestination(t *testing.T) {
	for _, accepted := range []bool{false, true} {
		t.Run(fmt.Sprint(accepted), func(t *testing.T) {
			a := pluginFixture(t, `
package.preload.destination = function()
	return {
		setup = function()
			wraith.commands.create("probe", function(ctx)
				assert(ctx.command.typed_name == "Probe" and ctx.command.name == "probe")
				wraith.notify("mapped")
			end, "destination", { aliases = { "Probe" } })
		end,
	}
end
wraith.plugins.load("destination")
local buffer = wraith.buffers.create({ lines = { "mapper buffer" } })
wraith.buffers.set_keymap(buffer, "buffer.normal", "x", "command.Probe")
wraith.buffers.set_keymap(buffer, "buffer.normal", "z", "command.help")
wraith.windows.open(buffer, { focus = true })
wraith.commands.create("retire", function()
	wraith.plugins.unload("destination")
end)
`)
			entry, _ := a.pluginManifest.LookupCommand("Probe")
			mapped := false
			for _, mutation := range a.pluginManifest.Surface {
				if mutation.Operation == "buffer.set_keymap" && mutation.Binding.Action == "command.Probe" {
					mapped = mutation.TargetOwner == entry.Binding.Owner && mutation.Owner != mutation.TargetOwner
				}
			}
			if !mapped {
				t.Fatal("alias mapping did not capture the destination owner")
			}
			deltas, err := preparePluginSurfaces(a.plugins, 1)
			if err != nil {
				t.Fatal(err)
			}
			a.installPluginSurfaces(deltas)
			view := a.focusedSurfaceView()
			if view == nil {
				t.Fatal("mapper window did not open")
			}
			bufferID := view.window.BufferID
			_, cmd := a.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune("x")})
			if cmd == nil {
				t.Fatalf("buffer alias mapping did not dispatch: %s", a.notice)
			}
			a.Update(cmd())
			if a.notice != "mapped" {
				t.Fatalf("buffer alias mapping reached the wrong callback: %s", a.notice)
			}

			message := a.runAction("command.retire", "")().(pluginResultMsg)
			if message.Result.Err != nil || message.Result.Manifest == nil {
				t.Fatalf("retirement failed to stage: %+v", message.Result)
			}
			if !accepted {
				a.focus = "prompt"
				a.Prompt.Set("new input")
			}
			a.Update(message)
			buffer, err := a.plugins.Surfaces().Buffer(bufferID)
			want := 2
			if accepted {
				want = 1
			}
			if err != nil || len(buffer.Keymaps) != want || buffer.Lines[0] != "mapper buffer" {
				t.Fatalf("retirement damaged mapper state: %+v; %v", buffer, err)
			}
			if accepted && buffer.Keymaps[0].Action != "command.help" {
				t.Fatal("retirement removed native mapping or retained destination mapping")
			}
			_, exists := a.pluginManifest.LookupCommand("Probe")
			if exists == accepted {
				t.Fatal("alias publication and copied mapping lifetime diverged")
			}
		})
	}
}
