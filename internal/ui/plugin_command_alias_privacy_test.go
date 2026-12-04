package ui

import (
	"testing"

	tea "github.com/charmbracelet/bubbletea"
)

// TestPublicAliasPrivacyUsesBothIdentities excludes secrets only after proving successful alias execution.
func TestPublicAliasPrivacyUsesBothIdentities(t *testing.T) {
	for _, route := range []string{"enter", "submit", "colon"} {
		for _, test := range []struct {
			line    string
			private bool
		}{
			{"Targets fixture-secret", true},
			{"Targets! fixture-secret", true},
			{"Preferences\t\u00a0providers.openai.api_key fixture-secret", true},
			{"Preferences!\tproviders.openai.api_key fixture-secret", true},
			{"envshortcut fixture-secret", true},
			{"env! fixture-secret", true},
			{"set\tproviders.openai.api_key fixture-secret", true},
			{"Public ordinary", false},
		} {
			t.Run(route+"/"+test.line, func(t *testing.T) {
				a := pluginFixture(t, `
local function complete()
	wraith.notify("complete")
end
wraith.commands.create("env", complete, "private environment", {
	aliases = { "Targets" },
	replace = true,
	bang = true,
})
wraith.commands.create("set", complete, "private settings", {
	aliases = { "Preferences" },
	replace = true,
	bang = true,
})
wraith.commands.create("probe", complete, "public", {
	aliases = { "envshortcut", "env!", "Public" },
})
`)
				admissionInput(a, route, test.line)
				entry := tea.KeyMsg{Type: tea.KeyEnter}
				if route == "submit" {
					entry.Type = tea.KeyCtrlS
				}
				_, cmd := a.Update(entry)
				if cmd == nil {
					t.Fatalf("private alias did not execute: %s", a.notice)
				}
				runScheduledProgram(t, a, cmd)
				want := 1
				if test.private {
					want = 0
				}
				persisted, err := a.Store.Inputs(a.Directory)
				if a.notice != "complete" || err != nil || len(a.inputHistory) != want || len(persisted) != want {
					t.Fatalf("alias execution or private history differs: %s; %v; %v; %v", a.notice, a.inputHistory, persisted, err)
				}
			})
		}
	}
}

// TestPublicSetAliasKeepsProviderSecretsPrivate checks typed privacy independently of the canonical command.
func TestPublicSetAliasKeepsProviderSecretsPrivate(t *testing.T) {
	for _, argument := range []string{"\u00a0providers.openai.api_key fixture-secret", "ordinary"} {
		t.Run(argument, func(t *testing.T) {
			a := pluginFixture(t, `
wraith.commands.create("probe", function(ctx)
	assert(ctx.command.name == "probe" and ctx.command.typed_name == "set")
	wraith.notify("complete")
end, "public", { aliases = { "set" }, replace = true })
`)
			admissionInput(a, "submit", "set\t"+argument)
			_, cmd := a.Update(tea.KeyMsg{Type: tea.KeyCtrlS})
			if cmd == nil {
				t.Fatalf("set alias was not admitted: %s", a.notice)
			}
			runScheduledProgram(t, a, cmd)
			want := 0
			if argument == "ordinary" {
				want = 1
			}
			persisted, err := a.Store.Inputs(a.Directory)
			if a.notice != "complete" || err != nil || len(persisted) != want || len(a.inputHistory) != want {
				t.Fatalf("typed set privacy differs: %v; %v; %v", persisted, a.inputHistory, err)
			}
		})
	}
}
