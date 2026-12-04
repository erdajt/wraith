package ui

import (
	"strings"
	"testing"

	tea "github.com/charmbracelet/bubbletea"
)

// TestTabSeparatedPrivateCommandsStayOutOfHistory protects newly accepted separators.
func TestTabSeparatedPrivateCommandsStayOutOfHistory(t *testing.T) {
	for _, line := range []string{
		"set\tproviders.openai.api_key fixture-secret",
		"set\t\nproviders.openai.api_key fixture-secret",
		"set\t\u00a0providers.openai.api_key fixture-secret",
		"env\tset TARGET_URL=fixture.invalid",
	} {
		t.Run(strings.Fields(line)[0], func(t *testing.T) {
			a := fixture(t)
			a.runCommand(line)
			if len(a.inputHistory) != 0 {
				t.Fatal("private command entered input history")
			}
			inputs, err := a.Store.Inputs(a.Directory)
			if err != nil || len(inputs) != 0 {
				t.Fatalf("private command persisted in input history: %v", err)
			}
		})
	}
}

// TestRepeatedCommandPrefixesRetainPrivateDrafts rejects malformed names before input changes.
func TestRepeatedCommandPrefixesRetainPrivateDrafts(t *testing.T) {
	for _, surface := range []string{"enter", "submit", "colon", "dispatcher"} {
		for _, command := range []string{"capture", "env", "set providers.openai.api_key"} {
			t.Run(surface+"/"+command, func(t *testing.T) {
				a := pluginFixture(t, `
wraith.commands.create("capture", function()
	error("must not execute")
end)
`)
				line := "/" + command + " fixture-secret"
				if surface == "colon" || surface == "dispatcher" {
					line = ":" + line
				}

				var cmd tea.Cmd
				if surface == "dispatcher" {
					a.Prompt.Set("unsent draft")
					cmd = a.runCommand(line)
				} else {
					cmd = submitArgumentInput(a, surface, line)
				}
				if cmd != nil {
					t.Fatal("malformed command reached callback dispatch")
				}
				switch surface {
				case "colon":
					if !a.commandMode || a.command != line {
						t.Fatal("malformed ex command was cleared or closed")
					}
				case "dispatcher":
					if a.Prompt.String() != "unsent draft" {
						t.Fatal("malformed command changed the draft")
					}
				default:
					if a.Prompt.String() != "/"+line {
						t.Fatal("malformed slash command was cleared")
					}
				}
				if len(a.inputHistory) != 0 {
					t.Fatal("malformed private command entered input history")
				}
				inputs, err := a.Store.Inputs(a.Directory)
				if err != nil || len(inputs) != 0 {
					t.Fatalf("malformed private command persisted in history: %v", err)
				}
				if a.notice == "" || strings.Contains(a.notice, "fixture-secret") {
					t.Fatalf("missing or unsafe prefix diagnostic: %q", a.notice)
				}
			})
		}
	}
}

// TestBangProviderSettingsStayOutOfHistory excludes optional and literal bang overrides.
func TestBangProviderSettingsStayOutOfHistory(t *testing.T) {
	for _, surface := range []string{"enter", "submit", "colon"} {
		for _, declaration := range []string{
			`"set", { replace = true, bang = true }`,
			`"set!", {}`,
		} {
			t.Run(surface+"/"+declaration, func(t *testing.T) {
				a := pluginFixture(t, `
local name, options = `+declaration+`
wraith.commands.create(name, function(ctx)
	assert(ctx.argument == "providers.openai.api_key fixture-secret")
	wraith.notify("complete")
end, "private settings", options)
`)
				cmd := submitArgumentInput(a, surface, "set!\tproviders.openai.api_key fixture-secret")
				if cmd == nil {
					t.Fatalf("private command was not dispatched: %s", a.notice)
				}
				runScheduledProgram(t, a, cmd)
				inputs, err := a.Store.Inputs(a.Directory)
				if err != nil || len(inputs) != 0 || len(a.inputHistory) != 0 {
					t.Fatalf("private bang command entered history: %v", err)
				}
			})
		}
	}
}
