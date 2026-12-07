package ui

import (
	"reflect"
	"testing"

	tea "github.com/charmbracelet/bubbletea"
)

// TestPublicAliasCompletionAndHelpUseAcceptedClaims exposes exact names and virtual parents without extra actions.
func TestPublicAliasCompletionAndHelpUseAcceptedClaims(t *testing.T) {
	a := pluginFixture(t, `
wraith.commands.create("probe", function()
	error("completion must not execute")
end, "original", { aliases = { "Probe", "Tools.Scan", "Literal!", "Shared" }, bang = true })
wraith.commands.create("other", function()
	error("completion must not execute")
end, "claimant", { aliases = { "Shared" }, replace = true })
`)
	for _, test := range []struct {
		query string
		want  []string
	}{
		{"Probe", []string{"Probe"}},
		{"PROBE", nil},
		{"Tools", []string{"Tools"}},
		{"Tools.", []string{"Tools.Scan"}},
		{"tools.", nil},
		{"Literal!", []string{"Literal!"}},
		{"Probe!", []string{"Probe!"}},
		{"Shared", []string{"Shared"}},
	} {
		var names []string
		for _, choice := range a.pluginCommands(test.query) {
			names = append(names, choice.Name)
		}
		if !reflect.DeepEqual(names, test.want) {
			t.Fatalf("query %q returned %v, want %v", test.query, names, test.want)
		}
	}
	shared := 0
	for _, entry := range a.helpItems() {
		if entry.Label == "/Tools" {
			t.Fatal("help advertised a virtual parent as executable")
		}
		if entry.Label == "/Shared" {
			shared++
			if entry.Detail != "claimant" {
				t.Fatal("help retained metadata from the hidden alias claim")
			}
		}
	}
	if shared != 1 || a.actions["command.Shared"].description != "claimant" {
		t.Fatal("help and actions disagree with the accepted alias claim")
	}
	for _, test := range []struct {
		draft, want string
		key         tea.KeyType
	}{
		{"/Tools", "/Tools.", tea.KeyEnter},
		{"/Tools.", "/Tools.Scan ", tea.KeyTab},
		{"/Probe!", "/Probe! ", tea.KeyTab},
	} {
		a.Prompt.Set(test.draft)
		_, cmd := a.Update(tea.KeyMsg{Type: test.key})
		if cmd != nil || a.Prompt.String() != test.want {
			t.Fatalf("completion dispatched or changed spelling: %q; %s", a.Prompt.String(), a.notice)
		}
	}
	if _, exists := a.actions["command.Probe!"]; exists || len(a.inputHistory) != 0 {
		t.Fatal("optional bang completion created an action or history")
	}
}

// TestPublicAliasLiteralAndNativeBangPrecedence keeps exact aliases and force commands ahead of suffix fallback.
func TestPublicAliasLiteralAndNativeBangPrecedence(t *testing.T) {
	a := pluginFixture(t, `
wraith.commands.create("probe", function(ctx)
	assert(ctx.command.name == "probe" and ctx.command.typed_name == "Probe!")
	assert(not ctx.command.bang)
	wraith.notify("complete")
end, "probe", { aliases = { "Probe", "Probe!", "q" }, bang = true, replace = true })
`)
	admissionInput(a, "enter", "Probe!")
	_, cmd := a.Update(tea.KeyMsg{Type: tea.KeyEnter})
	if cmd == nil {
		t.Fatalf("literal alias was not admitted: %s", a.notice)
	}
	runScheduledProgram(t, a, cmd)
	admissionInput(a, "colon", "q!")
	_, cmd = a.Update(tea.KeyMsg{Type: tea.KeyEnter})
	if cmd == nil {
		t.Fatalf("native force quit lost exact precedence: %s", a.notice)
	}
	if _, ok := cmd().(tea.QuitMsg); !ok {
		t.Fatal("native q! dispatched the plugin q alias")
	}
}

// TestPublicAliasInvalidSpellingsRetainDraft rejects unknown case and doubled suffixes before history.
func TestPublicAliasInvalidSpellingsRetainDraft(t *testing.T) {
	for _, route := range []string{"enter", "submit", "colon"} {
		for _, line := range []string{"PROBE private", "Probe!! private", "Plain! private"} {
			t.Run(route+"/"+line, func(t *testing.T) {
				a := pluginFixture(t, `
wraith.commands.create("probe", function()
	error("invalid spelling must not execute")
end, "probe", { aliases = { "Probe" }, bang = true })
wraith.commands.create("plain", function()
	error("unsupported bang must not execute")
end, "plain", { aliases = { "Plain" } })
`)
				if cmd := admissionInput(a, route, line)(); cmd != nil {
					t.Fatal("invalid alias spelling reached dispatch")
				}
				if route == "colon" {
					if !a.commandMode || a.command != line {
						t.Fatal("invalid alias cleared its colon draft")
					}
				} else if a.Prompt.String() != "/"+line {
					t.Fatal("invalid alias cleared its prompt draft")
				}
				persisted, err := a.Store.Inputs(a.Directory)
				if err != nil || len(a.inputHistory) != 0 || len(persisted) != 0 {
					t.Fatalf("invalid alias entered history: %v; %v", persisted, err)
				}
			})
		}
	}
}
