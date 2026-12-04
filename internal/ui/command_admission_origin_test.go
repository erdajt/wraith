package ui

import (
	"bytes"
	"reflect"
	"strings"
	"testing"
)

// TestNativeCommandAdapterPreservesInternalModalDispatch separates command spelling from the editor that submitted it.
func TestNativeCommandAdapterPreservesInternalModalDispatch(t *testing.T) {
	for _, source := range []commandInput{commandInputNone, commandInputPrompt, commandInputColon} {
		for _, line := range []string{"help", "/help", ":help"} {
			route := map[commandInput]string{commandInputNone: "internal", commandInputPrompt: "prompt", commandInputColon: "colon"}[source]
			t.Run(route+"/"+line, func(t *testing.T) {
				a := admissionFixture(t)
				a.Prompt.Set("draft remains")
				a.commandMode, a.command = true, "unfinished ex entry"
				a.popup = &menu{Kind: "settings"}
				popup, original := a.popup, a.Prompt
				before := admissionState(t, a)
				if source == commandInputNone {
					a.runCommand(line)
				} else {
					a.submitCommand(line, source)
				}
				if a.Prompt != original || a.Prompt.String() != "draft remains" || a.command != "unfinished ex entry" || !a.commandMode {
					t.Fatal("internal dispatch or refused input consumed another editor")
				}
				history, err := a.Store.Inputs(a.Directory)
				if err != nil {
					t.Fatal(err)
				}
				if source == commandInputNone {
					if a.popup == popup || a.popup.Kind != "help" || !reflect.DeepEqual(history, []string{"/help"}) {
						t.Fatalf("native internal adapter lost modal dispatch: %s", a.notice)
					}
				} else if a.popup != popup || !strings.Contains(a.notice, "current dialog") || len(history) != 0 || !bytes.Equal(before, admissionState(t, a)) {
					t.Fatal("actual editor submission bypassed its current dialog")
				}
			})
		}
	}
}

// TestInternalCommandAdapterKeepsProtectedInputGuards retains plugin, write and close ownership checks.
func TestInternalCommandAdapterKeepsProtectedInputGuards(t *testing.T) {
	for _, name := range []string{"probe", "q", "q!", "qa", "qa!", "w", "w!", "wq"} {
		t.Run(name, func(t *testing.T) {
			a := admissionFixture(t)
			a.Prompt.Set("retained draft")
			a.popup = &menu{Kind: "help"}
			before, original, popup := admissionState(t, a), a.Prompt, a.popup
			if cmd := a.runCommand(name); cmd != nil || !strings.Contains(a.notice, "current dialog") {
				t.Fatalf("internal command bypassed ownership: %s", a.notice)
			}
			if a.Prompt != original || a.popup != popup || !bytes.Equal(before, admissionState(t, a)) {
				t.Fatal("rejected internal command changed its editor or dialog")
			}
		})
	}
}

// TestNativeAdapterDoesNotRelaxActionOrOperationGuards keeps typed actions and native runtime restrictions intact.
func TestNativeAdapterDoesNotRelaxActionOrOperationGuards(t *testing.T) {
	for _, barrier := range []string{"mapped action", "busy", "demo"} {
		t.Run(barrier, func(t *testing.T) {
			a := admissionFixture(t)
			a.Prompt.Set("retained draft")
			a.popup = &menu{Kind: "settings"}
			popup, theme, session := a.popup, a.Config.Theme, a.Session.ID
			before := admissionState(t, a)
			diagnostic := "current dialog"
			switch barrier {
			case "mapped action":
				a.runAction("command.help", "")
			case "busy":
				a.busy = true
				diagnostic = "wait for the current operation"
				a.runCommand("theme nord")
			case "demo":
				a.demo = true
				diagnostic = "disabled in demo mode"
				a.runCommand("clear")
			}
			if !strings.Contains(a.notice, diagnostic) || a.popup != popup || a.Config.Theme != theme || a.Session.ID != session || !bytes.Equal(before, admissionState(t, a)) {
				t.Fatalf("native adapter relaxed an existing barrier: %s", a.notice)
			}
		})
	}
}
