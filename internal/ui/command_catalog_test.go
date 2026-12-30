package ui

import (
	"errors"
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/erdajt/wraith/internal/plugin"
)

// commandCatalogFixture adds detached alias entries for consumer tests without publishing them to the runtime.
func commandCatalogFixture(t *testing.T) *App {
	t.Helper()
	a := pluginFixture(t, `
wraith.commands.create("probe", function()
	error("projection must not execute")
end, "probe details", { arguments = true, bang = true })
wraith.commands.create("other", function()
	error("projection must not execute")
end, "other details")
`)
	for index := range a.pluginManifest.Commands {
		if a.pluginManifest.Commands[index].Name == "probe" {
			a.pluginManifest.Commands[index].Aliases = []string{"Probe", "Probe.child", "Tools.scan", "Literal!", "q", "Shared", "Hidden"}
		}
	}
	definitions := map[string]plugin.CommandEntry{}
	for _, name := range []string{"probe", "other"} {
		entry, ok := a.pluginManifest.LookupCommand(name)
		if !ok {
			t.Fatalf("missing real fixture command %q", name)
		}
		definitions[name] = entry
	}
	for _, token := range []string{"Probe", "Probe.child", "Tools.scan", "Literal!", "q", "Shared"} {
		name := "probe"
		if token == "Shared" {
			name = "other"
		}
		entry := definitions[name]
		entry.Binding.LookupName = token
		a.pluginManifest.CommandCatalog = slices.DeleteFunc(a.pluginManifest.CommandCatalog, func(current plugin.CommandEntry) bool {
			return current.Binding.LookupName == token
		})
		a.pluginManifest.CommandCatalog = append(a.pluginManifest.CommandCatalog, entry)
	}
	slices.SortFunc(a.pluginManifest.CommandCatalog, func(a, b plugin.CommandEntry) int {
		return strings.Compare(a.Binding.LookupName, b.Binding.LookupName)
	})
	a.actions = a.pluginActions(a.pluginManifest)
	return a
}

// TestCommandCatalogResolvesExactVisibleClaims retains complete lookup identity and exact bang precedence.
func TestCommandCatalogResolvesExactVisibleClaims(t *testing.T) {
	a := commandCatalogFixture(t)
	for _, test := range []struct {
		token, lookup, canonical, kind string
		bang                           bool
	}{
		{"probe", "probe", "probe", "plugin", false},
		{"Probe", "Probe", "probe", "plugin", false},
		{"Probe!", "Probe", "probe", "plugin", true},
		{"Literal!", "Literal!", "probe", "plugin", false},
		{"q", "q", "probe", "plugin", false},
		{"q!", "q!", "q!", "native", false},
		{"Shared", "Shared", "other", "plugin", false},
	} {
		entry, bang, err := a.resolvePluginCommand(test.token)
		want, _ := a.pluginManifest.LookupCommand(test.lookup)
		if err != nil || !reflect.DeepEqual(entry, want) || entry.Binding.Name != test.canonical || entry.Binding.Kind != test.kind || bang != test.bang {
			t.Fatalf("lookup %q changed destination: %+v, bang=%t, %v", test.token, entry, bang, err)
		}
	}
	for _, token := range []string{"PROBE", "Hidden", "Tools", "other!", "Literal!!", "Probe!!"} {
		if _, _, err := a.resolvePluginCommand(token); err == nil {
			t.Fatalf("unavailable token %q resolved", token)
		}
	}
	for _, token := range []string{"Probe", "Probe.child", "Literal!", "q", "Shared"} {
		entry, _ := a.pluginManifest.LookupCommand(token)
		if registered, ok := a.actions["command."+token]; !ok || registered.description != entry.Description {
			t.Fatalf("visible action %q lost winning metadata", token)
		}
	}
	for _, token := range []string{"Hidden", "Probe!"} {
		if _, ok := a.actions["command."+token]; ok {
			t.Fatalf("unpublished or synthesized token %q became an action", token)
		}
	}
	if _, ok := a.actions["prompt.send"]; !ok {
		t.Fatal("command catalog replaced unrelated host actions")
	}
}

// TestCommandCatalogRejectsStaleAliasEffects compares the lookup claim even when the original canonical remains
// visible.
func TestCommandCatalogRejectsStaleAliasEffects(t *testing.T) {
	a := commandCatalogFixture(t)
	old, _ := a.pluginManifest.LookupCommand("Probe")
	newEntry, _ := a.pluginManifest.LookupCommand("other")
	newEntry.Binding.LookupName = "Probe"
	index := slices.IndexFunc(a.pluginManifest.CommandCatalog, func(entry plugin.CommandEntry) bool { return entry.Binding.LookupName == "Probe" })
	a.pluginManifest.CommandCatalog[index] = newEntry
	call := plugin.CommandCall{Binding: old.Binding, TypedName: "Probe", Origin: "action", SourceOrigin: "action"}
	cmd, _, admitted := a.executePluginCommand(plugin.Effect{Name: "command.execute", Data: call})
	if cmd != nil || admitted || a.notice != "lua command: destination changed" || len(a.inputHistory) != 0 {
		t.Fatalf("stale alias effect passed consumer validation: %s", a.notice)
	}
	canonical, _ := a.pluginManifest.LookupCommand("probe")
	if canonical.Binding.Callback != old.Binding.Callback {
		t.Fatal("fixture hid the canonical destination")
	}
}

// TestNativeCatalogRemainsAvailableWithoutLua seeds exact native aliases before startup errors are reported.
func TestNativeCatalogRemainsAvailableWithoutLua(t *testing.T) {
	a := fixture(t)
	a.PluginError(errors.New("invalid startup configuration"))
	for _, token := range []string{"q", "q!", "qa", "qa!", "w", "w!", "wq", "h", "?", "help"} {
		entry, bang, err := a.resolvePluginCommand(token)
		if err != nil || bang || entry.Binding != (plugin.CommandBinding{Kind: "native", Name: token, LookupName: token}) {
			t.Fatalf("native %q unavailable without lua: %+v, %v", token, entry, err)
		}
	}
	if !slices.Contains(PluginActions(), "command.?") {
		t.Fatal("native help token absent from shared action constructor")
	}
}

// TestCatalogHelpListsOnlyExecutableClaims shows visible aliases without exposing hidden declarations or virtual
// parents.
func TestCatalogHelpListsOnlyExecutableClaims(t *testing.T) {
	a := commandCatalogFixture(t)
	items := a.helpItems()
	for _, token := range []string{"probe", "Probe", "Probe.child", "Tools.scan", "Literal!", "q", "Shared"} {
		entry, _ := a.pluginManifest.LookupCommand(token)
		matches := 0
		for _, item := range items {
			if item.Label == "/"+token {
				matches++
				if item.Detail != entry.Description {
					t.Fatalf("help %q lost winning description", token)
				}
			}
		}
		if matches != 1 {
			t.Fatalf("help contains %d entries for executable token %q", matches, token)
		}
	}
	for _, item := range items {
		if item.Label == "/Hidden" || item.Label == "/Tools" || item.Label == "/Probe!" {
			t.Fatalf("help presented an unavailable token as executable: %+v", item)
		}
	}
}

// TestCommandCatalogRejectsMissingRuntime distinguishes a retained definition from an available callback worker.
func TestCommandCatalogRejectsMissingRuntime(t *testing.T) {
	a := commandCatalogFixture(t)
	entry, _ := a.pluginManifest.LookupCommand("Probe")
	a.plugins = nil
	a.Prompt.Set("retained input")
	if cmd := a.callPluginCommand(entry, "raw", "Probe", "action", false); cmd != nil || a.notice != "lua: command runtime is unavailable" {
		t.Fatalf("missing worker silently accepted a direct callback: %s", a.notice)
	}
	call := plugin.CommandCall{Binding: entry.Binding, Argument: "raw", TypedName: "Probe", Origin: "action", SourceOrigin: "action"}
	if cmd, _, admitted := a.executePluginCommand(plugin.Effect{Name: "command.execute", Data: call}); cmd != nil || admitted || a.notice != "lua command: runtime is unavailable" {
		t.Fatalf("missing worker silently accepted a typed callback: %s", a.notice)
	}
	if a.Prompt.String() != "retained input" || len(a.inputHistory) != 0 {
		t.Fatal("missing worker changed input or recorded history")
	}
}
