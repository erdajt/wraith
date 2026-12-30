package ui

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"testing"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/erdajt/wraith/internal/session"
)

// adder is a package that adds to every request, and to none while its command said so. it counts how often it is
// asked.
const adder = `
package.preload.adder = function() return { setup = function()
 local asked, does = 0, "add"
 wraith.commands.create("adder", function(ctx) does = ctx.argument end, "what the package does", { arguments = true })
 wraith.requests.before("adder.notes", function(ctx)
  asked = asked + 1
  if does == "wait" then wraith.notify("asked and waiting") return end
  if does == "fail" then error("no luck") end
  if does == "much" then wraith.invocation.finish(ctx.invocation.id, { notices = { { text = string.rep("much ", 400) } } }) return end
  if does == "nothing" then wraith.invocation.finish(ctx.invocation.id, asked % 2 == 1 and {} or { notices = {} }) return end
  local now = (ctx.data.continues and "goes on " or "begins ") .. asked .. (ctx.data.on_screen and " here" or "")
  wraith.invocation.finish(ctx.invocation.id, { notices = {
   { text = "once at private.example", shown = "told once", key = "once" },
   { text = "request " .. now, after = true },
  } })
 end)
end } end
wraith.plugins.load("adder")`

// adding is a conversation whose requests a package adds to, and what the model is sent.
func adding(t *testing.T) (*App, <-chan string) {
	t.Helper()
	a := pluginFixture(t, inlineTools+adder)
	private(a, "TARGET=private.example")
	a.popup = nil
	return a, modelCalls(a, func(string) string { return "noted" })
}

// spokenIn lists who said what in a conversation, in short.
func spokenIn(s session.Session) string {
	var all []string
	for _, m := range s.Messages {
		line, _, _ := strings.Cut(m.Content, "\n")
		all = append(all, m.Role+" "+line)
	}
	return strings.Join(all, " | ")
}

// TestAPackageAddsToARequest around the prompt that begins a turn and at the end of one that goes on, is asked once for
// each request, and tells what has a key once.
func TestAPackageAddsToARequest(t *testing.T) {
	a, sent := adding(t)
	runWorkspace(t, a, prompt(a, "first")(), func(ctx context.Context, loop func(func() tea.Cmd)) error {
		if err := settled(ctx, loop, func() bool { return len(sent) == 1 && turnOver(a)() }); err != nil {
			return err
		}
		loop(prompt(a, "second"))
		if err := settled(ctx, loop, func() bool { return len(sent) == 2 && turnOver(a)() }); err != nil {
			return err
		}
		loop(func() tea.Cmd { return requestsTool(a, "lookup", `{"key":"alpha"}`) })
		if err := settled(ctx, loop, func() bool { return len(sent) == 3 && turnOver(a)() }); err != nil {
			return err
		}
		loop(func() tea.Cmd { a.queued = []string{"queued"}; return a.sendQueued() })
		return settled(ctx, loop, func() bool { return len(sent) == 4 && turnOver(a)() })
	})
	got := spokenIn(a.Session)
	for _, order := range []string{
		"notice once at wraith::TARGET | user first | notice request begins 1 here | assistant noted | user second | notice request begins 2 here | assistant noted",
		"tool reply (untrusted evidence) | notice request goes on 3 here | assistant noted | user queued | notice request begins 4 here | assistant noted",
	} {
		if !strings.Contains(got, order) {
			t.Errorf("%q is not in\n%s", order, got)
		}
	}
	saved, err := a.Store.Load(a.Session.ID)
	if err != nil || spokenIn(saved) != got {
		t.Fatalf("saved is %s, %v", spokenIn(saved), err)
	}
	if first := <-sent; !strings.Contains(first, "once at wraith::TARGET") || !strings.Contains(first, "request begins 1") || strings.Contains(first, "private.example") {
		t.Fatalf("the model was sent %s", first)
	}
}

// TestARequestGoesOnWithoutAPackage that fails, has nothing to add, or takes too long, and names it while the model
// answers.
func TestARequestGoesOnWithoutAPackage(t *testing.T) {
	const told = "adder.notes added nothing to the request: "
	for does, named := range map[string]bool{"fail": true, "nothing": false, "wait": true} {
		t.Run(does, func(t *testing.T) {
			t.Parallel()
			a, _ := adding(t)
			answer := make(chan struct{})
			sent := modelCalls(a, func(string) string { <-answer; return "noted" })
			var notice string
			runWorkspace(t, a, a.runCommand("adder "+does), func(ctx context.Context, loop func(func() tea.Cmd)) error {
				loop(prompt(a, "first"))
				err := settled(ctx, loop, func() bool { notice = a.notice; return a.busy })
				if close(answer); err != nil {
					return err
				}
				if err := settled(ctx, loop, func() bool { return len(sent) == 1 && turnOver(a)() }); err != nil || does != "nothing" {
					return err
				}
				loop(prompt(a, "second"))
				err = settled(ctx, loop, func() bool { notice += a.notice; return len(sent) == 2 && turnOver(a)() })
				return err
			})
			if got := strings.ReplaceAll(spokenIn(a.Session), "user second | assistant noted", ""); strings.TrimSuffix(got, " | ") != "user first | assistant noted" {
				t.Fatal(got)
			}
			if strings.Contains(notice, told) != named {
				t.Fatalf("while the model answers the notice is %q", notice)
			}
		})
	}
}

// TestAPromptIsTakenBackWhileAPackageIsAsked and is asked about anew when it is sent again.
func TestAPromptIsTakenBackWhileAPackageIsAsked(t *testing.T) {
	a, sent := adding(t)
	runWorkspace(t, a, a.runCommand("adder wait"), func(ctx context.Context, loop func(func() tea.Cmd)) error {
		loop(prompt(a, "first"))
		if err := settled(ctx, loop, func() bool { return a.notice == "asked and waiting" }); err != nil {
			return err
		}
		loop(func() tea.Cmd { a.cancelInput(); return a.runCommand("adder add") })
		var draft string
		loop(func() tea.Cmd { draft = a.Prompt.String(); return nil })
		if draft != "first" || a.notes.asking != nil {
			return fmt.Errorf("the draft is %q", draft)
		}
		loop(func() tea.Cmd { return a.submit() })
		return settled(ctx, loop, func() bool { return len(sent) == 1 && turnOver(a)() })
	})
	if got := spokenIn(a.Session); got != "notice once at wraith::TARGET | user first | notice request begins 2 here | assistant noted" {
		t.Fatal(got)
	}
}

// TestWhatAPackageAddsLeavesNoRoom and the user is asked to compact before anything is sent, with their words saved.
func TestWhatAPackageAddsLeavesNoRoom(t *testing.T) {
	a, sent := adding(t)
	runWorkspace(t, a, a.runCommand("adder much"), func(ctx context.Context, loop func(func() tea.Cmd)) error {
		loop(func() tea.Cmd {
			a.Config.Context = a.chatUsed() + a.Config.ReplyLimit + 180
			return prompt(a, "first")()
		})
		return settled(ctx, loop, func() bool { return a.popup != nil && a.popup.Kind == "overflow" })
	})
	if got := spokenIn(a.Session); len(sent) != 0 || !strings.HasPrefix(got, "notice much ") || !strings.HasSuffix(got, " | user first") {
		t.Fatalf("%d requests were sent: %.200s", len(sent), got)
	}
}

// TestAnAnswerThatCannotBeUsedIsNone: too many notices of a package, and a tool's reply that names a file it read.
func TestAnAnswerThatCannotBeUsedIsNone(t *testing.T) {
	notes := strings.TrimSuffix(strings.Repeat(`{"text":"x"},`, maxNotes+1), ",")
	if said, err := readNotes(json.RawMessage(`{"notices":[`+notes+`]}`), "adder"); err == nil {
		t.Errorf("%d notices were taken", len(said))
	}
	if said, err := readNotes(json.RawMessage(`{"notices":[`+strings.TrimPrefix(notes, `{"text":"x"},`)+`]}`), "adder"); err != nil || len(said) != maxNotes {
		t.Errorf("%d notices, %v", len(said), err)
	}
	for _, named := range []string{`"read":{"path":"a"}`, `"change":{"path":"a","content":""}`} {
		if r := inlineReply(json.RawMessage(`{"text":"done",` + named + `}`)); r.text != "" || !strings.Contains(r.failure, "names a file in its reply") {
			t.Errorf("%s was taken: %+v", named, r)
		}
	}
}
