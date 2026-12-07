package ui

import (
	"bytes"
	"strings"
	"testing"
)

// TestCommandAdmissionGuardsKeepOwnedInput checks barriers before a textual command can consume either editor.
func TestCommandAdmissionGuardsKeepOwnedInput(t *testing.T) {
	for _, source := range []commandInput{commandInputPrompt, commandInputColon} {
		route := "prompt"
		if source == commandInputColon {
			route = "colon"
		}
		for _, test := range []struct {
			name, line, diagnostic string
			block                  func(*App)
		}{
			{"callback depth", "probe", "chain limit", func(a *App) { a.pluginDepth = 8 }},
			{"plugin command in menu", "probe", "current dialog", func(a *App) { a.popup = &menu{Kind: "help"} }},
			{"plugin dialog", "probe", "current dialog", func(a *App) { a.pluginDialog = &pluginDialog{runtime: a.plugins} }},
			{"native dialog", "theme nord", "current dialog", func(a *App) { a.popup = &menu{Kind: "help"} }},
			{"editing", "probe", "current dialog", func(a *App) { a.editing = true }},
			{"approval", "probe", "current dialog", func(a *App) { a.proposal = &proposal{Command: "printf approved"} }},
			{"terminal", "probe", "return to the conversation", func(a *App) { a.focus = "terminal0" }},
		} {
			t.Run(route+"/"+test.name, func(t *testing.T) {
				a := admissionFixture(t)
				a.Prompt.Set("retained draft")
				line := ":" + test.line
				if source == commandInputPrompt {
					line = "/" + test.line
					a.Prompt.Set(line)
				} else {
					a.commandMode, a.command = true, test.line
				}
				a.syncNativeSurfaces()
				test.block(a)
				before, original := admissionState(t, a), a.Prompt
				popup, dialog, proposal, focus := a.popup, a.pluginDialog, a.proposal, a.focus

				if cmd := a.submitCommand(line, source); cmd != nil || !strings.Contains(a.notice, test.diagnostic) {
					t.Fatalf("command bypassed its barrier: %s", a.notice)
				}
				if a.Prompt != original || !bytes.Equal(before, admissionState(t, a)) || a.popup != popup || a.pluginDialog != dialog || a.proposal != proposal || a.focus != focus {
					t.Fatal("refused command changed its input or dismissed another input owner")
				}
				history, err := a.Store.Inputs(a.Directory)
				if err != nil || len(history) != 0 {
					t.Fatalf("refused command entered saved history: %v", err)
				}
			})
		}
	}
}
