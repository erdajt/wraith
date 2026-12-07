package ui

import (
	"reflect"
	"slices"
	"strings"
	"testing"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/erdajt/wraith/internal/plugin"
)

// TestCatalogCompletionUsesVisibleExactTokens excludes hidden declarations and preserves case and winning metadata.
func TestCatalogCompletionUsesVisibleExactTokens(t *testing.T) {
	a := commandCatalogFixture(t)
	for _, test := range []struct {
		query string
		want  []string
	}{
		{"Probe", []string{"Probe"}},
		{"probe", []string{"probe"}},
		{"PROBE", nil},
		{"Hidden", nil},
		{"Tools", []string{"Tools"}},
		{"Tools.", []string{"Tools.scan"}},
		{"tools.", nil},
		{"Probe.", []string{"Probe.child"}},
		{"Literal!", []string{"Literal!"}},
		{"Probe!", []string{"Probe!"}},
	} {
		var names []string
		for _, choice := range a.pluginCommands(test.query) {
			names = append(names, choice.Name)
		}
		if !reflect.DeepEqual(names, test.want) {
			t.Fatalf("query %q returned %v, want %v", test.query, names, test.want)
		}
	}
	for _, query := range []string{"Probe", "Shared", "q"} {
		entry, _ := a.pluginManifest.LookupCommand(query)
		choices := a.pluginCommands(query)
		if len(choices) == 0 || choices[0] != (commandSpec{Name: query, Description: entry.Description, NeedsArgument: entry.NeedsArgument}) {
			t.Fatalf("completion %q lost winning metadata: %+v", query, choices)
		}
	}
	seen := map[string]bool{}
	for _, choice := range a.pluginCommands("") {
		if seen[choice.Name] {
			t.Fatalf("completion repeated token %q", choice.Name)
		}
		seen[choice.Name] = true
	}
}

// TestCatalogCompletionKeysNavigateWithoutDispatching uses real key handling for dotted parents and optional bang.
func TestCatalogCompletionKeysNavigateWithoutDispatching(t *testing.T) {
	a := commandCatalogFixture(t)
	for _, test := range []struct {
		draft, want string
		key         tea.KeyType
	}{
		{"/Tools", "/Tools.", tea.KeyEnter},
		{"/Tools.", "/Tools.scan ", tea.KeyTab},
		{"/Probe", "/Probe.", tea.KeyTab},
		{"/Probe!", "/Probe! ", tea.KeyTab},
		{"/Literal!", "/Literal! ", tea.KeyTab},
	} {
		a.Prompt.Set(test.draft)
		if cmd := a.key(tea.KeyMsg{Type: test.key}); cmd != nil || a.Prompt.String() != test.want {
			t.Fatalf("completion changed %q to %q or dispatched: %s", test.draft, a.Prompt.String(), a.notice)
		}
	}
	for _, draft := range []string{"/Probe\t'opaque  ", "/Probe raw  argument", "/Probe\ntext"} {
		a.Prompt.Set(draft)
		if _, _, active := a.completions(); active || a.Prompt.String() != draft {
			t.Fatalf("name completion consumed an argument-bearing draft: %q", draft)
		}
	}
	if len(a.inputHistory) != 0 || len(a.Session.Messages) != 0 {
		t.Fatal("completion navigation recorded input or sent a model prompt")
	}
}

// TestCatalogRebuildDropsRemovedAliasActions restores native metadata without retaining consumer-only aliases.
func TestCatalogRebuildDropsRemovedAliasActions(t *testing.T) {
	a := commandCatalogFixture(t)
	a.pluginManifest.CommandCatalog = slices.DeleteFunc(a.pluginManifest.CommandCatalog, func(entry plugin.CommandEntry) bool {
		return entry.Binding.LookupName == "q" || entry.Binding.LookupName == "Probe"
	})
	for _, entry := range plugin.NativeCommandCatalog(PluginActions()) {
		if entry.Binding.Name == "q" {
			a.pluginManifest.CommandCatalog = append(a.pluginManifest.CommandCatalog, entry)
		}
	}
	slices.SortFunc(a.pluginManifest.CommandCatalog, func(a, b plugin.CommandEntry) int {
		return strings.Compare(a.Binding.LookupName, b.Binding.LookupName)
	})
	a.actions = a.pluginActions(a.pluginManifest)
	if _, ok := a.actions["command.Probe"]; ok || len(a.pluginCommands("Probe")) != 1 {
		t.Fatal("removed alias remained executable or lost its virtual child parent")
	}
	entry, bang, err := a.resolvePluginCommand("q")
	if err != nil || bang || entry.Binding.Kind != "native" || entry.Binding.Name != "q" {
		t.Fatalf("removed override did not restore native q: %+v, %v", entry, err)
	}
}

// TestCatalogUnknownNamesKeepTheirEntry rejects unknown exact tokens before slash or colon input is cleared.
func TestCatalogUnknownNamesKeepTheirEntry(t *testing.T) {
	for _, surface := range []string{"enter", "submit", "colon"} {
		for _, input := range []string{"PROBE", "missing raw  argument"} {
			t.Run(surface+"/"+input, func(t *testing.T) {
				a := commandCatalogFixture(t)
				if cmd := submitArgumentInput(a, surface, input); cmd != nil {
					t.Fatal("unknown catalog token reached dispatch")
				}
				if surface == "colon" {
					if !a.commandMode || a.command != input {
						t.Fatal("unknown command cleared colon entry")
					}
				} else if a.Prompt.String() != "/"+input {
					t.Fatal("unknown command cleared slash entry")
				}
				if len(a.inputHistory) != 0 || len(a.Session.Messages) != 0 {
					t.Fatal("unknown command entered history or model context")
				}
			})
		}
	}
}
