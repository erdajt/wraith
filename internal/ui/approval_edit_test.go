package ui

import (
	"os"
	"slices"
	"strings"
	"testing"

	"github.com/erdajt/wraith/internal/variables"
)

// saves answers the approval on screen by saving text in the editor, and returns what the editor showed. meanwhile is
// what happens while it is open.
func saves(t *testing.T, a *App, text string, meanwhile ...func()) string {
	t.Helper()
	if a.proposal == nil {
		t.Fatalf("nothing waits for the user: %q", a.notice)
	}
	kind := "run"
	if a.proposal.Extension != nil {
		kind = "extension-tool"
	}
	if a.approvalAction("edit"); a.editorFile == nil {
		t.Fatalf("no editor: %q", a.notice)
	}
	shown, err := os.ReadFile(a.editorFile.Path)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(a.editorFile.Path, []byte(text), 0600); err != nil {
		t.Fatal(err)
	}
	for _, happens := range meanwhile {
		happens()
	}
	a.finishEdit(editedMsg{Kind: kind, File: a.editorFile})
	return string(shown)
}

// TestAnEditedRequestPassesEveryGateAgain shows references in the editor, puts what was saved before the other gates
// without its private values, and asks the user once.
func TestAnEditedRequestPassesEveryGateAgain(t *testing.T) {
	for name, c := range map[string]struct{ arguments, edit string }{
		"inspect":         {`{"message":"alpha wraith::TARGET"}`, `{"message":"beta private.example"}`},
		"request_command": {`{"command":"printf %s wraith::TARGET","reason":"test","title":"print the target"}`, `printf '%s beta' private.example`},
	} {
		a, _ := approvalApp(t, "")
		a.environmentCommand("set TARGET=private.example", false)
		a.popup = nil
		asked, saw := 0, ""
		a.gates = slices.Insert(a.gates, 0, says("guard", &asked, func(call *pendingCall) (decision, error) {
			saw = string(call.Arguments)
			return decision{Verdict: "allow"}, nil
		}))
		makes(a, name, c.arguments)
		if shown := saves(t, a, c.edit); !strings.Contains(shown, "wraith::TARGET") || strings.Contains(shown, "private.example") {
			t.Fatalf("%s: the editor shows %s", name, shown)
		}
		jobs := a.jobs.Snapshot()
		if asked != 2 || !strings.Contains(saw, "beta") || !strings.Contains(saw, "wraith::TARGET") || strings.Contains(saw, "private.example") {
			t.Fatalf("%s: asked %d times and saw %s", name, asked, saw)
		}
		if a.popup != nil || len(jobs) != 1 || !strings.Contains(jobs[0].Record.Command, "beta") || !strings.Contains(jobs[0].Record.Command, "private.example") {
			t.Fatalf("%s: popup %v, jobs %+v · %q", name, a.popup, jobs, a.notice)
		}
		if jobs[0].Record.Changed != "the user" || jobs[0].Record.Title != "" {
			t.Fatalf("%s: nobody is told that the user edited it: %+v", name, jobs[0].Record)
		}
		if unasked := a.toolCalls; unasked != 0 {
			t.Fatalf("%s: an edited request counts as one nobody was asked about", name)
		}
	}
}

// TestAnEditThatIsNotWhatRunsIsAskedAbout puts a request to the user again when a gate or a setting changed it after
// they saved it, and runs none that cannot be made.
func TestAnEditThatIsNotWhatRunsIsAskedAbout(t *testing.T) {
	for name, c := range map[string]struct {
		edit   string
		change func(*App)
		asks   bool
		says   string
	}{
		"by a gate": {`printf beta`, func(a *App) {
			a.gates[0] = says("guard", new(int), func(call *pendingCall) (decision, error) {
				if strings.Contains(string(call.Arguments), "gamma") {
					return decision{Verdict: "allow"}, nil
				}
				return decision{Verdict: "replace", Arguments: []byte(`{"command":"printf gamma","reason":"test"}`)}, nil
			})
		}, true, "printf gamma"},
		"told when it ends": {`printf beta`, func(a *App) {
			a.gates[0] = says("guard", new(int), func(call *pendingCall) (decision, error) {
				if strings.Contains(string(call.Arguments), "notify") {
					return decision{Verdict: "allow"}, nil
				}
				return decision{Verdict: "replace", Arguments: []byte(`{"command":"printf beta","reason":"test","notify":true}`)}, nil
			})
		}, true, "printf beta"},
		"by a setting":     {`printf beta`, func(a *App) { a.Config.Terminal.Directory = t.TempDir() }, true, "printf beta"},
		"not at all":       {`printf beta`, func(*App) {}, false, ""},
		"unknown variable": {`printf wraith::MISSING`, func(*App) {}, true, "printf alpha"},
		"empty":            {"  \n", func(*App) {}, true, "printf alpha"},
	} {
		a, _ := approvalApp(t, "")
		a.gates = slices.Insert(a.gates, 0, says("guard", new(int), func(*pendingCall) (decision, error) { return decision{Verdict: "allow"}, nil }))
		makes(a, "request_command", askedCalls["request_command"])
		c.change(a)
		saves(t, a, c.edit)
		if pending := a.proposal != nil; pending != c.asks || len(a.jobs.Snapshot()) != map[bool]int{false: 1}[c.asks] {
			t.Fatalf("%s: pending %t, %d jobs · %q", name, pending, len(a.jobs.Snapshot()), a.notice)
		}
		if c.asks && a.proposal.Command != c.says {
			t.Fatalf("%s: %q waits", name, a.proposal.Command)
		}
	}
}

// TestTheUserMayEditAsOftenAsTheyLike lets a gate change each of their versions and gives none of them up.
func TestTheUserMayEditAsOftenAsTheyLike(t *testing.T) {
	a, _ := approvalApp(t, "")
	a.gates = slices.Insert(a.gates, 0, says("guard", new(int), func(call *pendingCall) (decision, error) {
		if strings.Contains(string(call.Arguments), "again") {
			return decision{Verdict: "replace", Arguments: []byte(`{"command":"printf fixed","reason":"test"}`)}, nil
		}
		return decision{Verdict: "allow"}, nil
	}))
	makes(a, "request_command", askedCalls["request_command"])
	for range gateRounds + gateRestarts {
		saves(t, a, "printf again")
		if a.proposal == nil || a.taken() == nil {
			t.Fatalf("the request is gone: %+v · %q", a.Session.Messages, a.notice)
		}
	}
	if a.approvalAction("run"); len(a.jobs.Snapshot()) != 1 {
		t.Fatalf("it did not run: %q", a.notice)
	}
}

// TestAnEditIsKeptWhateverChangesMeanwhile puts what the user saved before the gates there are by then.
func TestAnEditIsKeptWhateverChangesMeanwhile(t *testing.T) {
	for name, change := range map[string]func(*App, *int){
		"a variable": func(a *App, _ *int) {
			a.Variables = variables.NewSnapshot([]variables.Entry{{Name: "NEW", Value: "something-new"}}, nil)
		},
		"a gate": func(a *App, asked *int) {
			a.gates = slices.Insert(a.gates, 0, says("more", asked, func(*pendingCall) (decision, error) { return decision{Verdict: "allow"}, nil }))
		},
	} {
		asked := 0
		a, _ := approvalApp(t, "")
		makes(a, "request_command", askedCalls["request_command"])
		saves(t, a, "printf beta", func() { change(a, &asked) })
		if a.proposal != nil {
			if a.proposal.Command != "printf beta" {
				t.Fatalf("%s: %q waits · %q", name, a.proposal.Command, a.notice)
			}
			a.approvalAction("run")
		}
		if jobs := a.jobs.Snapshot(); len(jobs) != 1 || jobs[0].Record.Command != "printf beta" || asked != map[string]int{"a gate": 1}[name] {
			t.Fatalf("%s: jobs %+v, asked %d · %q", name, jobs, asked, a.notice)
		}
	}
}
