package ui

import (
	"encoding/json"
	"reflect"
	"strings"
	"testing"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/erdajt/wraith/internal/plugin"
)

// TestCommandInputRoutesRetainCallbackOwnership consumes only the editor belonging to the submitted command.
func TestCommandInputRoutesRetainCallbackOwnership(t *testing.T) {
	for _, route := range []string{"enter", "submit", "colon", "direct"} {
		t.Run(route, func(t *testing.T) {
			a := admissionFixture(t)
			a.Prompt.Set("existing draft")
			line := "probe\tfirst  'unfinished\t雪  "
			if route == "direct" {
				line = ":" + line
				a.commandMode, a.command = true, "unfinished ex entry"
			}
			submit := admissionInput(a, route, line)
			original := a.Prompt
			if route != "direct" {
				submit = func() tea.Cmd {
					entry := tea.KeyMsg{Type: tea.KeyEnter}
					if route == "submit" {
						entry.Type = tea.KeyCtrlS
					}
					_, command := a.Update(entry)
					return command
				}
			}
			cmd := submit()
			if cmd == nil {
				t.Fatalf("command was not admitted: %s", a.notice)
			}
			if route == "enter" || route == "submit" {
				if a.Prompt == original || a.Prompt.String() != "" {
					t.Fatal("slash submission did not replace its command editor")
				}
			} else if a.Prompt != original || a.Prompt.String() != "existing draft" {
				t.Fatal("non-prompt submission consumed the unrelated draft")
			}
			if route == "colon" && (a.commandMode || a.command != "") {
				t.Fatal("admitted colon command retained its ex entry")
			}
			if route == "direct" && (!a.commandMode || a.command != "unfinished ex entry") {
				t.Fatal("direct dispatch consumed the unrelated ex entry")
			}
			if len(a.inputHistory) != 1 || a.inputHistory[0] != "/probe first  'unfinished\t雪" {
				t.Fatalf("accepted input was not recorded once: %#v", a.inputHistory)
			}

			message := cmd().(pluginResultMsg)
			if message.Result.Err != nil || len(message.Result.Effects) != 2 {
				t.Fatalf("callback failed: %+v", message.Result)
			}
			var observed struct {
				Target, Argument, Prompt string
				Surfaces                 plugin.SurfaceIndex
			}
			if err := json.Unmarshal([]byte(message.Result.Effects[0].Argument), &observed); err != nil {
				t.Fatal(err)
			}
			if observed.Target != a.pluginInputTarget() || observed.Argument != "first  'unfinished\t雪  " || observed.Prompt != a.Prompt.String() || !reflect.DeepEqual(observed.Surfaces, a.plugins.Surfaces().Index()) {
				t.Fatal("callback snapshot differs from the admitted editor or native mirrors")
			}
			a.Update(message)
			if a.Prompt.String() != "accepted callback" {
				t.Fatalf("admitted callback lost its input ownership: %s", a.notice)
			}
		})
	}
}

// TestCommandPreflightKeepsRejectedInput leaves syntax and native guard failures out of persistent history.
func TestCommandPreflightKeepsRejectedInput(t *testing.T) {
	for _, route := range []string{"enter", "submit", "colon"} {
		for _, test := range []struct {
			name, line, diagnostic string
			change                 func(*App)
		}{
			{"unknown", "missing-command", "unknown command", func(*App) {}},
			{"unsupported bang", "theme! nord", "bang", func(*App) {}},
			{"busy", "theme nord", "wait for the current operation", func(a *App) { a.busy = true }},
			{"demo", "clear", "disabled in demo mode", func(a *App) { a.demo = true }},
			{"missing runtime", "probe", "runtime is unavailable", func(a *App) { a.plugins = nil }},
		} {
			t.Run(route+"/"+test.name, func(t *testing.T) {
				a := admissionFixture(t)
				a.Prompt.Set("retained draft")
				submit := admissionInput(a, route, test.line)
				test.change(a)
				pointer, text, position := a.Prompt, a.Prompt.String(), a.Prompt.Pos
				command, mode := a.command, a.commandMode
				session, theme := a.Session.ID, a.Config.Theme
				if cmd := submit(); cmd != nil || !strings.Contains(a.notice, test.diagnostic) {
					t.Fatalf("command did not report its admission failure: %s", a.notice)
				}
				if a.Prompt != pointer || a.Prompt.String() != text || a.Prompt.Pos != position || a.command != command || a.commandMode != mode || a.Session.ID != session || a.Config.Theme != theme {
					t.Fatal("rejected command changed editor or workspace state")
				}
				history, err := a.Store.Inputs(a.Directory)
				if err != nil || len(history) != 0 || len(a.inputHistory) != 0 {
					t.Fatalf("rejected command entered input history: %v", err)
				}
			})
		}
	}
}

// TestNativeNilResultsStillConsumeAdmittedInput separates synchronous handler outcomes from preflight denial.
func TestNativeNilResultsStillConsumeAdmittedInput(t *testing.T) {
	for _, line := range []string{"help", "settings", "theme invalid-theme"} {
		t.Run(line, func(t *testing.T) {
			a := fixture(t)
			submit := admissionInput(a, "submit", line)
			original := a.Prompt
			if cmd := submit(); cmd != nil {
				t.Fatal("synchronous native command unexpectedly queued work")
			}
			if a.Prompt == original || a.Prompt.String() != "" || len(a.inputHistory) != 1 || a.inputHistory[0] != "/"+line {
				t.Fatal("nil-return native handler was mistaken for rejected admission")
			}
			if line == "theme invalid-theme" && !strings.Contains(a.notice, "theme") {
				t.Fatal("native semantic error was lost")
			}
		})
	}
}
