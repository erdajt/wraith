package plugin

import (
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"testing"

	"github.com/erdajt/wraith/internal/config"
)

// TestPendingCommandRejectsChangedStagedDestination rolls back target changes before publication.
func TestPendingCommandRejectsChangedStagedDestination(t *testing.T) {
	for _, operation := range []string{"replace", "delete", "release", "unload"} {
		t.Run(operation, func(t *testing.T) {
			r := openTestRuntime(t, fmt.Sprintf(`
package.preload.destination = function()
	return {
		setup = function()
			wraith.commands.create("probe", function()
				wraith.notify("original")
			end)
		end,
		change = function()
			local operation = %q
			if operation == "replace" then
				wraith.commands.create("probe", function()
					wraith.notify("changed")
				end, "changed", { replace = true })
			elseif operation == "delete" then
				wraith.commands.delete("probe")
			else
				assert(wraith.commands.release("probe"))
			end
		end,
	}
end
wraith.plugins.load("destination")
wraith.commands.create("change", function()
	wraith.commands.run("probe")
	if %q == "unload" then
		wraith.plugins.unload("destination")
	else
		wraith.plugins.call("destination", "change")
	end
end)
`, operation, operation))
			m := r.Manifest()
			pending, err := r.Submit(m.Commands[1].Callback, "", nil, m.Config)
			if err != nil {
				t.Fatal(err)
			}
			result := receiveResult(t, pending)
			if result.Err == nil || result.Manifest != nil || len(result.Effects) != 0 {
				t.Fatalf("changed target escaped staging: %+v", result)
			}
			current := r.Manifest()
			if !reflect.DeepEqual(current.Commands, m.Commands) || !slices.Equal(current.Callbacks, m.Callbacks) {
				t.Fatal("failed destination change damaged accepted registrations")
			}
			call := CommandCall{Binding: current.Commands[0].Binding(), TypedName: "probe", Origin: "action", SourceOrigin: "action"}
			pending, err = r.SubmitCommand(call, nil, m.Config, "")
			if err != nil {
				t.Fatal(err)
			}
			result = receiveResult(t, pending)
			if result.Err != nil || len(result.Effects) != 1 || result.Effects[0].Argument != "original" {
				t.Fatalf("rollback lost destination behavior: %+v", result)
			}
		})
	}
}

// TestCommandPublicationGatesNewDestination makes acceptance mandatory before deferred execution.
func TestCommandPublicationGatesNewDestination(t *testing.T) {
	for _, accepted := range []bool{false, true} {
		t.Run(fmt.Sprint(accepted), func(t *testing.T) {
			r := openTestRuntime(t, `
wraith.commands.create("load", function()
	package.preload.destination = function()
		return {
			setup = function()
				wraith.commands.create("probe", function()
					wraith.notify("called")
				end)
			end,
		}
	end
	wraith.plugins.load("destination")
	wraith.commands.run("probe", { argument = "original" })
	wraith.commands.create("unrelated", function() end)
end)
`)
			m := r.Manifest()
			pending, err := r.Submit(m.Commands[0].Callback, "", nil, m.Config)
			if err != nil {
				t.Fatal(err)
			}
			result := receiveResult(t, pending)
			if result.Err != nil || result.Manifest == nil || len(result.Effects) != 1 {
				t.Fatalf("new destination failed to stage: %+v", result)
			}
			effect := result.Effects[0]
			call, ok := effect.Data.(CommandCall)
			if !ok || effect.Name != "command.execute" || call.Binding != result.Manifest.Commands[1].Binding() || call.Binding.Owner == effect.Owner {
				t.Fatalf("producer and destination ownership confused: %+v", effect)
			}
			if _, err := r.SubmitCommand(call, nil, m.Config, ""); err == nil {
				t.Fatal("unpublished destination entered queue")
			}
			if err := r.Acknowledge(result.Revision, accepted); err != nil {
				t.Fatal(err)
			}
			pending, err = r.SubmitCommand(call, nil, m.Config, "")
			if !accepted {
				if err == nil || pending != nil || len(r.Manifest().Commands) != 1 {
					t.Fatal("rejected publication retained its destination")
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			result = receiveResult(t, pending)
			if result.Err != nil || len(result.Effects) != 1 || result.Effects[0].Argument != "called" {
				t.Fatalf("accepted destination did not execute: %+v", result)
			}
		})
	}
}

// TestNativeCommandExecutionStaysBound rejects staged overrides instead of rerouting native effects.
func TestNativeCommandExecutionStaysBound(t *testing.T) {
	for _, override := range []bool{false, true} {
		t.Run(fmt.Sprint(override), func(t *testing.T) {
			dir := t.TempDir()
			source := `
wraith.commands.create("call", function(ctx)
	assert(not pcall(wraith.commands.run, "q", { bang = true }))
	assert(not pcall(wraith.commands.run, "q!", { bang = true }))
	wraith.commands.run("q!", { argument = "  native  " })
	if ctx.override then
		wraith.commands.create("q!", function()
			error("must not execute")
		end, "override", { replace = true })
	end
end)
`
			if err := os.WriteFile(filepath.Join(dir, "init.lua"), []byte(source), 0600); err != nil {
				t.Fatal(err)
			}
			r, err := openAt(t.Context(), dir, config.Default(), []string{"command.q", "command.q!"})
			if err != nil {
				t.Fatal(err)
			}
			t.Cleanup(r.Close)
			m := r.Manifest()
			pending, err := r.Submit(m.Commands[0].Callback, "", map[string]any{"override": override}, m.Config)
			if err != nil {
				t.Fatal(err)
			}
			result := receiveResult(t, pending)
			if override {
				if result.Err == nil || result.Manifest != nil || len(result.Effects) != 0 || !reflect.DeepEqual(r.Manifest().Commands, m.Commands) {
					t.Fatalf("native effect escaped replacement rollback: %+v", result)
				}
				return
			}
			if result.Err != nil || len(result.Effects) != 1 {
				t.Fatalf("native run failed: %+v", result)
			}
			call, ok := result.Effects[0].Data.(CommandCall)
			if !ok || result.Effects[0].Name != "command.execute" || call.Binding != (CommandBinding{Kind: "native", Name: "q!", LookupName: "q!"}) || call.Argument != "  native  " || call.TypedName != "q!" || call.Bang || call.Origin != "action" || call.SourceOrigin != "action" {
				t.Fatalf("native run changed exact identity: %+v", result.Effects)
			}
		})
	}
}
