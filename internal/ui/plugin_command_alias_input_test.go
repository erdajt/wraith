package ui

import (
	"encoding/json"
	"fmt"
	"testing"

	tea "github.com/charmbracelet/bubbletea"
)

// TestPublicAliasInputRoutes preserves spelling and raw arguments through real input dispatch.
func TestPublicAliasInputRoutes(t *testing.T) {
	for _, route := range []string{"enter", "submit", "colon", "action"} {
		for _, bang := range []bool{false, true} {
			if route == "action" && bang {
				continue
			}
			t.Run(fmt.Sprintf("%s/bang=%t", route, bang), func(t *testing.T) {
				a := pluginFixture(t, `
wraith.commands.create("probe", function(ctx)
	wraith.prompt.set(wraith.json.encode({ argument = ctx.argument, command = ctx.command }))
	wraith.notify("complete")
end, "probe", { aliases = { "Probe" }, bang = true })
`)
				typed, origin := "Probe", "slash"
				if bang {
					typed += "!"
				}
				argument := "first  'unfinished\t雪  "
				var cmd tea.Cmd
				if route == "action" {
					origin = "action"
					cmd = a.runAction("command.Probe", argument)
				} else {
					admissionInput(a, route, typed+"\t"+argument)
					entry := tea.KeyMsg{Type: tea.KeyEnter}
					if route == "submit" {
						entry.Type = tea.KeyCtrlS
					} else if route == "colon" {
						origin = "colon"
					}
					_, cmd = a.Update(entry)
				}
				if cmd == nil {
					t.Fatalf("alias was not admitted: %s", a.notice)
				}
				runScheduledProgram(t, a, cmd)
				var observed struct {
					Argument string
					Command  struct {
						Name         string
						TypedName    string `json:"typed_name"`
						Origin       string
						SourceOrigin string `json:"source_origin"`
						Bang         bool
					}
				}
				if err := json.Unmarshal([]byte(a.Prompt.String()), &observed); err != nil {
					t.Fatal(err)
				}
				command := observed.Command
				if observed.Argument != argument || command.Name != "probe" || command.TypedName != typed || command.Origin != origin || command.SourceOrigin != origin || command.Bang != bang {
					t.Fatalf("alias changed callback input: %+v", observed)
				}
				wantHistory := 1
				if route == "action" {
					wantHistory = 0
				}
				persisted, err := a.Store.Inputs(a.Directory)
				if err != nil || len(a.inputHistory) != wantHistory || len(persisted) != wantHistory {
					t.Fatalf("alias input history differs: %v; %v; %v", a.inputHistory, persisted, err)
				}
			})
		}
	}
}

// TestPublicAliasQueueRefusalRetainsInput leaves a real alias draft intact when publication blocks dispatch.
func TestPublicAliasQueueRefusalRetainsInput(t *testing.T) {
	a := pluginFixture(t, `
wraith.commands.create("probe", function()
	error("queue refusal must not run")
end, "probe", { aliases = { "Probe" } })
wraith.commands.create("hold", function()
	wraith.commands.create("temporary", function() end)
end)
`)
	drain := fillAdmissionQueue(t, a)
	defer drain()
	a.Prompt.Set("/Probe private draft")
	original, position := a.Prompt, a.Prompt.Pos
	_, cmd := a.Update(tea.KeyMsg{Type: tea.KeyCtrlS})
	if cmd != nil || a.Prompt != original || a.Prompt.Pos != position || a.Prompt.String() != "/Probe private draft" {
		t.Fatalf("refused alias changed input: %s", a.notice)
	}
	persisted, err := a.Store.Inputs(a.Directory)
	if err != nil || len(a.inputHistory) != 0 || len(persisted) != 0 {
		t.Fatalf("refused alias entered history: %v; %v", persisted, err)
	}
}
