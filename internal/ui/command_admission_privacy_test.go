package ui

import (
	"strings"
	"testing"

	"github.com/erdajt/wraith/internal/commandline"
	"github.com/erdajt/wraith/internal/plugin"
)

// TestCommandPreparationClassifiesBothNames checks dormant alias metadata without bypassing runtime admission.
func TestCommandPreparationClassifiesBothNames(t *testing.T) {
	for _, test := range []struct {
		name, canonical, lookup, argument string
		bang, private                     bool
	}{
		{"canonical environment", "env", "Targets", "set DOMAIN=fixture.invalid", false, true},
		{"typed environment", "probe", "environment", "fixture-secret", false, true},
		{"canonical providers", "set", "Preferences", "\u00a0providers.openai.api_key fixture-secret", false, true},
		{"canonical bang providers", "set", "Preferences", "\n\tproviders.openai.api_key fixture-secret", true, true},
		{"typed providers", "probe", "set", "\u2003providers.openai.api_key fixture-secret", false, true},
		{"typed bang providers", "probe", "set", "providers.openai.api_key fixture-secret", true, true},
		{"literal environment bang", "probe", "env!", "fixture-secret", false, true},
		{"public settings", "set", "Preferences", "theme nord", false, false},
		{"public command", "probe", "Probe", "ordinary argument", false, false},
	} {
		t.Run(test.name, func(t *testing.T) {
			a := admissionFixture(t)
			entry, ok := a.pluginManifest.LookupCommand("probe")
			if !ok {
				t.Fatal("probe fixture is missing")
			}
			entry.Binding.Name, entry.Binding.LookupName = test.canonical, test.lookup
			entry.Bang = test.bang
			a.pluginManifest.CommandCatalog = []plugin.CommandEntry{entry}
			typed := test.lookup
			if test.bang {
				typed += "!"
			}
			a.Prompt.Set("unchanged draft")
			original := a.Prompt
			prepared, valid := a.prepareCommand(commandline.Parse("/"+typed+"\t"+test.argument), "slash", commandInputPrompt)
			if !valid || prepared.private != test.private || prepared.parsed.Argument != test.argument {
				t.Fatalf("privacy classification lost original or canonical identity: %+v, %s", prepared, a.notice)
			}
			if prepared.entry.Binding.Name != test.canonical || prepared.parsed.Name != typed {
				t.Fatal("preparation rewrote the captured command names")
			}
			if a.Prompt != original || a.Prompt.String() != "unchanged draft" || len(a.inputHistory) != 0 {
				t.Fatal("classification changed input or recorded a command")
			}
			history, err := a.Store.Inputs(a.Directory)
			if err != nil || len(history) != 0 || strings.Contains(a.notice, "fixture-secret") {
				t.Fatalf("preparation exposed private input: %v", err)
			}
		})
	}
}
