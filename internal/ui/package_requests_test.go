package ui

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strings"
	"testing"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/erdajt/wraith/internal/session"
)

// adder adds to every request until its command says so, and counts how often it is asked.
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
	if said, err := readRequestAnswer(json.RawMessage(`{"notices":[`+notes+`]}`), "adder"); err == nil {
		t.Errorf("%d notices were taken", len(said.Notices))
	}
	if said, err := readRequestAnswer(json.RawMessage(`{"notices":[`+strings.TrimPrefix(notes, `{"text":"x"},`)+`]}`), "adder"); err != nil || len(said.Notices) != maxNotes {
		t.Errorf("%d notices, %v", len(said.Notices), err)
	}
	for _, named := range []string{`"read":{"path":"a"}`, `"change":{"path":"a","content":""}`} {
		if r := inlineReply(json.RawMessage(`{"text":"done",` + named + `}`)); r.text != "" || !strings.Contains(r.failure, "names a file in its reply") {
			t.Errorf("%s was taken: %+v", named, r)
		}
	}
}

// thinker tells what it is asked about and wants the level of thinking its command names.
const thinker = `
assert(wraith.capabilities.requests_think)
local level, held
wraith.commands.create("level", function(ctx) level = ctx.argument end, "", { arguments = true })
wraith.commands.create("hold", function() held = true end, "")
wraith.requests.before("old", function(ctx) wraith.invocation.finish(ctx.invocation.id, { notices = {} }) end, { priority = 20 })
wraith.requests.before("late", function(ctx)
 if held then held = false wraith.notify("asked and waiting") return end
 wraith.invocation.finish(ctx.invocation.id, { think = level, notices = {
  { text = ("%d %d [%s]"):format(ctx.data.compactions, #ctx.data.prompt, ctx.data.prompt:sub(1, 60):gsub("%s+", " ")), after = true },
 } })
end, { priority = 10 })
wraith.requests.before("early", function(ctx) wraith.invocation.finish(ctx.invocation.id, { think = "low" }) end)`

// TestAPackageSeesThePromptAndChoosesTheThinking for one request, where the last that asks decides and a level the
// model lacks is told once. the prompt is whole, without private values, and with what the user wrote
// meanwhile, but not what a package did.
func TestAPackageSeesThePromptAndChoosesTheThinking(t *testing.T) {
	a := pluginFixture(t, inlineTools+thinker)
	private(a, "TARGET=private.example")
	a.popup = nil
	a.Info.Thinking.Values = []any{"low", "high"}
	a.Session.Compactions, a.Config.Context = 2, 200000
	answer := make(chan struct{}, 1)
	calls := modelCalls(a, func(string) string { <-answer; return "noted" })
	var thought []any
	inner := a.Client.HTTP.Transport
	a.Client.HTTP.Transport = transport(func(r *http.Request) (*http.Response, error) {
		if r.URL.Path == "/api/chat" {
			data, _ := io.ReadAll(r.Body)
			var body struct{ Think any }
			if err := json.Unmarshal(data, &body); err != nil {
				return nil, err
			}
			thought = append(thought, body.Think)
			r.Body = io.NopCloser(bytes.NewReader(data))
		}
		return inner.RoundTrip(r)
	})

	long := strings.Repeat("ä", 40<<10)
	var said []string
	runWorkspace(t, a, nil, func(ctx context.Context, loop func(func() tea.Cmd)) error {
		sent := 0
		turn := func(start func() tea.Cmd) error {
			sent++
			loop(start)
			if err := settled(ctx, loop, func() bool { return len(calls) == sent && a.busy }); err != nil {
				return err
			}
			loop(func() tea.Cmd { said = append(said, a.notice); return nil })
			answer <- struct{}{}
			return settled(ctx, loop, turnOver(a))
		}
		for _, step := range []struct {
			level string
			start func() tea.Cmd
		}{
			{"high", prompt(a, "ask private.example")},
			{"high", func() tea.Cmd { return requestsTool(a, "lookup", `{"key":"alpha"}`) }},
			{"", prompt(a, long)},
			{"vast", prompt(a, "third")},
			{"vast", prompt(a, "fourth")},
		} {
			loop(func() tea.Cmd { return a.runCommand("level " + step.level) })
			if err := turn(step.start); err != nil {
				return err
			}
		}

		loop(func() tea.Cmd { return a.runCommand("hold") })
		loop(prompt(a, "fifth"))
		if err := settled(ctx, loop, func() bool { return a.notice == "asked and waiting" }); err != nil {
			return err
		}
		return turn(func() tea.Cmd {
			a.queued = append(a.queued, "and more")
			cmd, _ := a.sendConversation(a.conversation, "from a package", false)
			return cmd
		})
	})

	if got := fmt.Sprint(thought); got != "[high high low <nil> <nil> <nil>]" {
		t.Errorf("the model thought %s", got)
	}
	got := spokenIn(a.Session)
	for _, told := range []string{"2 18 [ask wraith::TARGET]", "2 0 []", "2 65536 [ä", "2 15 [fifth and more]"} {
		if !strings.Contains(got, "notice "+told) {
			t.Errorf("%q was not told: %.600s", told, got)
		}
	}
	const lacks = "has no thinking level vast"
	if len(said) != 6 || !strings.Contains(said[3], lacks) || strings.Contains(said[4], lacks) || strings.Contains(said[0], lacks) {
		t.Errorf("the user was told %q", said)
	}
}

// TestThePromptOfAnAgentIsTheUsersWhenTheyWroteIt and not when it was given to the agent.
func TestThePromptOfAnAgentIsTheUsersWhenTheyWroteIt(t *testing.T) {
	a := pluginFixture(t, `wraith.requests.before("slow", function() end)`)
	for _, direct := range []bool{false, true} {
		c := begin(t, a, conversationSpec{Prompt: "look", direct: direct})
		want := map[bool]string{true: "look"}[direct]
		a.within(c, func() tea.Cmd {
			if got := a.writtenPrompt(); got != want || a.queuedPrompt() != "look" {
				t.Errorf("direct %v: the user wrote %q", direct, got)
			}
			a.queued, a.direct = append(a.queued, "and here"), true
			if got := a.writtenPrompt(); got != strings.TrimPrefix(want+"\n\nand here", "\n\n") {
				t.Errorf("direct %v: then the user wrote %q", direct, got)
			}
			return nil
		})
	}
}

// TestPackagesAreAskedAnewAfterACompaction that made room for what they added, and hear of it.
func TestPackagesAreAskedAnewAfterACompaction(t *testing.T) {
	a := pluginFixture(t, `
wraith.requests.before("counter", function(ctx)
 local count = ctx.data.compactions
 wraith.invocation.finish(ctx.invocation.id, { notices = { { text = count == 0 and ("much "):rep(400) or "compacted " .. count, after = true } } })
end)`)
	a.popup = nil
	for range 4 {
		a.Session.Messages = append(a.Session.Messages, session.Message{Role: "user", Content: strings.Repeat("look ", 400)}, session.Message{Role: "assistant", Content: "it is the same"})
	}
	modelCalls(a, func(string) string { return `{"summary":"on it","facts":["the port is 8080"],"missing":[]}` })
	runWorkspace(t, a, nil, func(ctx context.Context, loop func(func() tea.Cmd)) error {
		loop(func() tea.Cmd {
			a.Config.Context = a.chatUsed() + a.Config.ReplyLimit + 180
			return prompt(a, "first")()
		})
		if err := settled(ctx, loop, func() bool { return a.popup != nil && a.popup.Kind == "overflow" }); err != nil {
			return err
		}
		loop(func() tea.Cmd { return a.key(tea.KeyMsg{Type: tea.KeyEnter}) })
		return settled(ctx, loop, func() bool { return a.Session.Compactions == 1 && turnOver(a)() })
	})
	if got := spokenIn(a.Session); !strings.Contains(got, " | notice compacted 1 | assistant ") {
		t.Fatalf("%q: %.300s", a.notice, got[max(0, len(got)-300):])
	}
}

// TestAPromptQueuedWhileFilesAreReadIsShownToPackages with a private value that is new since they were asked first.
func TestAPromptQueuedWhileFilesAreReadIsShownToPackages(t *testing.T) {
	a, seen, write, _ := provided(t, `
wraith.requests.before("looker", function(ctx)
 local said = ctx.data.prompt:find("secret") and "clear" or "hidden"
 wraith.invocation.finish(ctx.invocation.id, { notices = { { text = said .. " " .. select(2, ctx.data.prompt:gsub("wraith::TOKEN", "")), after = true } } })
end)`)
	h := &preparing{}
	a.begin = h.hook
	runWorkspace(t, a, prompt(a, "open first-secret")(), func(ctx context.Context, loop func(func() tea.Cmd)) error {
		if err := settled(ctx, loop, func() bool { return h.times == 1 }); err != nil {
			return err
		}
		write("value", "second-secret")
		loop(func() tea.Cmd { return a.runCommand("changed") })
		if err := settled(ctx, loop, func() bool { return !a.provided.fresh }); err != nil {
			return err
		}
		loop(prompt(a, "then second-secret"))
		loop(func() tea.Cmd { return h.settle(nil, nil) })
		if err := settled(ctx, loop, func() bool { return h.times == 2 }); err != nil {
			return err
		}
		loop(func() tea.Cmd { return h.settle(nil, nil) })
		return settled(ctx, loop, func() bool { return len(seen) == 1 && turnOver(a)() })
	})
	if got := spokenIn(a.Session); !strings.Contains(got, "notice hidden 2 | assistant ") || strings.Count(got, "notice ") != 1 {
		t.Fatal(got)
	}
}
