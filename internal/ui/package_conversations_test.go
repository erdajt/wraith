package ui

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"slices"
	"strings"
	"testing"
	"time"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/erdajt/wraith/internal/session"
)

// crew runs conversations of its own: its command asks for one thing and publishes the answer, its tool starts one with
// a copy of what the assistant knows.
const crew = `
package.preload.crew = function() return { setup = function()
 local asked = 0
 local function ask(kind, options, done)
  wraith.conversations[kind](options, function(ctx)
   asked = asked + 1
   local answer = ctx.data.ok and ctx.data.result or { code = ctx.data.error.code }
   answer.asked = asked
   wraith.status.set("answer", { text = kind, data = answer })
   if done then done() end
  end)
 end
 wraith.commands.create("ask", function(ctx)
  local kind, options = ctx.argument:match("^(%S+) (.*)$")
  ask(kind, assert(loadstring("return " .. options))())
 end, "ask for a conversation", { arguments = true })
 wraith.tools.register("branch", {
  description = "start one with a copy", inline = true, parameters = { type = "object" },
  run = function(ctx)
   ask("create", { copy = true, label = "branch", text = "carry on", notice = { text = "you are a copy", shown = "a copy" } }, function()
    wraith.invocation.finish(ctx.invocation.id, "branched")
   end)
  end,
 })
 wraith.tools.register("later", {
  description = "start one with a copy, as a job", approval = "none", background = true, parameters = { type = "object" },
  run = function(ctx)
   ask("create", { copy = true, label = "branch", text = "carry on" }, function()
    wraith.invocation.finish(ctx.invocation.id, "branched")
   end)
  end,
 })
end } end
wraith.plugins.load("crew")`

// crewAnswer is the last answer the crew got.
type crewAnswer struct {
	Asked                 int
	ID, Run, Status, Code string
}

// crewSaid is what the crew published last.
func crewSaid(a *App) (last crewAnswer) {
	_ = json.Unmarshal(a.statusValues["crew"]["answer"].Data, &last)
	return last
}

// asksFor has the crew ask for something, also while a question is open, and waits for the answer.
func asksFor(ctx context.Context, a *App, loop func(func() tea.Cmd), kind, options string) (got crewAnswer, err error) {
	before := -1
	err = settled(ctx, loop, func() bool {
		if before < 0 {
			before = crewSaid(a).Asked
			return false
		}
		return true
	})
	if err != nil {
		return got, err
	}
	loop(func() tea.Cmd {
		entry, _ := a.pluginManifest.LookupCommand("ask")
		return a.callPlugin(entry.Binding.Callback, "", kind+" "+options)
	})
	err = settled(ctx, loop, func() bool { got = crewSaid(a); return got.Asked > before })
	if err != nil {
		err = fmt.Errorf("%s %s: %w", kind, options, err)
	}
	return got, err
}

// heldOpen answers every request with "noted" but one that ends with the text, which stays open until it is given up.
func heldOpen(a *App, text string) <-chan string {
	seen := make(chan string, 32)
	a.Client.HTTP.Transport = transport(func(r *http.Request) (*http.Response, error) {
		body, _ := io.ReadAll(r.Body)
		if r.URL.Path != "/api/chat" {
			return response(`{"models":[{"name":"test-model"}],"done":true}`), nil
		}
		seen <- string(body)
		var asked struct{ Messages []session.Message }
		if json.Unmarshal(body, &asked); strings.Contains(asked.Messages[len(asked.Messages)-1].Content, text) {
			<-r.Context().Done()
			return nil, r.Context().Err()
		}
		return response(`{"done":true,"message":{"role":"assistant","content":"noted"}}`), nil
	})
	return seen
}

// TestAPackageRunsAConversation starts one beside the user's own, hears where it is, gives it more to do when it rests
// and finds what became of it on disk.
func TestAPackageRunsAConversation(t *testing.T) {
	a := pluginFixture(t, crew)
	a.environmentCommand("set TARGET=private.example", false)
	a.popup = nil
	heldOpen(a, "never")
	var first, second crewAnswer
	runWorkspace(t, a, nil, func(ctx context.Context, loop func(func() tea.Cmd)) (err error) {
		if first, err = asksFor(ctx, a, loop, "create", `{ label = "scout", text = "look at private.example", notice = { text = "report briefly", shown = "told to report" } }`); err != nil {
			return err
		}
		if err = settled(ctx, loop, func() bool { return len(a.background) == 0 }); err != nil {
			return err
		}
		second, err = asksFor(ctx, a, loop, "send", `{ session = "`+first.ID+`", text = "and then?" }`)
		if err != nil {
			return err
		}
		return settled(ctx, loop, func() bool { return len(a.background) == 0 })
	})
	saved, err := a.Store.Load(first.ID)
	if err != nil || second.Status != "started" || second.Run == first.Run || first.Run == "" {
		t.Fatalf("%+v %+v %v", first, second, err)
	}
	if saved.Run == nil || *saved.Run != (session.Run{By: "crew", ID: second.Run, Reason: "replied"}) || saved.Draft != "" || saved.Label != "scout" || saved.Parent != a.Session.ID {
		t.Fatalf("saved %+v %+v", saved.Run, saved)
	}
	if m := saved.Messages; len(m) != 5 || m[0].Role != "notice" || m[0].Shown != "told to report" || m[1].Content != "look at wraith::TARGET" || m[3].Content != "and then?" {
		t.Fatalf("saved %+v", saved.Messages)
	}
	if !slices.Equal(a.Session.Children, []session.Child{{ID: first.ID, Name: "scout"}}) {
		t.Fatalf("the parent names %+v", a.Session.Children)
	}
	if data := workspaceSessionMetadata(a.Session); data["children"] == nil || data["run"] != nil || workspaceSessionMetadata(saved)["run"] == nil {
		t.Fatalf("a package is not told of them: %+v", data)
	}
}

// TestACopyEndsWithTheCallThatAskedForIt and holds nothing that is the parent's alone.
func TestACopyEndsWithTheCallThatAskedForIt(t *testing.T) {
	a := pluginFixture(t, crew)
	a.Session.DeliveredRuns, a.Session.Run = []string{session.ID()}, &session.Run{By: "crew", ID: session.ID()}
	seen := modelCalls(a, func(all string) string {
		if strings.Contains(all, "carry on") || strings.Contains(all, "branched") {
			return "noted"
		}
		return "```wraith-tool\n{\"tool\":\"extension\",\"name\":\"branch\",\"arguments\":{}}\n```"
	})
	runWorkspace(t, a, prompt(a, "split up")(), func(ctx context.Context, loop func(func() tea.Cmd)) error {
		if err := sent(ctx, seen, "branched"); err != nil {
			return err
		}
		return settled(ctx, loop, func() bool { return crewSaid(a).ID != "" && len(a.background) == 0 && !a.busy })
	})
	saved, err := a.Store.Load(crewSaid(a).ID)
	if err != nil || len(saved.Messages) != 5 {
		t.Fatalf("saved %+v %v", saved.Messages, err)
	}
	m := saved.Messages
	if m[0].Content != "split up" || m[1].Call == nil || m[2].Content != "you are a copy" || m[2].Shown != "a copy" || m[2].Call == nil || m[2].Call.ID != m[1].Call.ID || m[3].Content != "carry on" {
		t.Fatalf("saved %+v", m)
	}
	if len(saved.DeliveredRuns) != 0 || saved.Run == a.Session.Run || len(saved.Children) != 0 || len(holding(a.Session, "branched")) != 1 {
		t.Fatalf("it took what is the parent's: %+v", saved)
	}
}

// TestACopyLeavesOutWhatCameAfterTheCall that asked for it: news can arrive while the call is out.
func TestACopyLeavesOutWhatCameAfterTheCall(t *testing.T) {
	for _, tool := range []string{"branch", "later"} {
		a := pluginFixture(t, crew)
		heldOpen(a, "never")
		call := session.Call{ID: "call_" + session.ID(), Name: tool, Arguments: json.RawMessage(`{}`)}
		a.Session.Messages = []session.Message{
			{Role: "user", Content: "split up"}, {Role: "assistant", Call: &call}, {Role: "notice", Content: "the build ended"},
		}
		a.agentStopped = false
		a.queueCalls([]session.Call{call})
		runWorkspace(t, a, a.runCall(), func(ctx context.Context, loop func(func() tea.Cmd)) error {
			return settled(ctx, loop, func() bool { return crewSaid(a).ID != "" && len(a.background) == 0 && !a.busy })
		})
		saved, err := a.Store.Load(crewSaid(a).ID)
		if err != nil || len(holding(saved, "split up")) != 1 || len(holding(saved, "the build ended")) != 0 || len(holding(a.Session, "the build ended")) != 1 {
			t.Fatalf("saved %+v %v", saved.Messages, err)
		}
	}
}

// TestAnAgentCannotStartAnother through a tool of a package either.
func TestAnAgentCannotStartAnother(t *testing.T) {
	for _, tool := range []string{"branch", "later"} {
		a := pluginFixture(t, crew)
		modelCalls(a, func(all string) string {
			if strings.Contains(all, "tool: "+tool) || strings.Contains(all, "\""+tool+"\",\"arguments") {
				return "noted"
			}
			return "```wraith-tool\n{\"tool\":\"extension\",\"name\":\"" + tool + "\",\"arguments\":{}}\n```"
		})
		_, first, err := a.startConversation(conversationSpec{Prompt: "look", Label: "scout"}, nil)
		if err != nil {
			t.Fatal(err)
		}
		runWorkspace(t, a, first, func(ctx context.Context, loop func(func() tea.Cmd)) error {
			return settled(ctx, loop, func() bool { return crewSaid(a).Asked == 1 && len(a.background) == 0 })
		})
		if got := crewSaid(a); got.Code != "refused" || len(a.Session.Children) != 1 {
			t.Fatalf("%s: %+v, agents %+v", tool, got, a.Session.Children)
		}
	}
}

// TestAPromptReachesAConversationWhateverItDoes and the answer says what it met.
func TestAPromptReachesAConversationWhateverItDoes(t *testing.T) {
	a := pluginFixture(t, crew)
	seen := heldOpen(a, "take your time")
	runWorkspace(t, a, nil, func(ctx context.Context, loop func(func() tea.Cmd)) error {
		first, err := asksFor(ctx, a, loop, "create", `{ label = "scout", text = "take your time" }`)
		if err != nil {
			return err
		}
		if err := sent(ctx, seen, "take your time"); err != nil {
			return err
		}
		for _, step := range []struct {
			options, status string
			meanwhile       func(c *conversation)
		}{
			{`text = "later"`, "queued", nil},
			{`text = "take your time again", interrupt = true`, "interrupted", nil},
			{`text = "decide first", interrupt = true`, "deciding", func(c *conversation) { c.popup = &menu{Kind: "help"} }},
		} {
			loop(func() tea.Cmd {
				if c := a.background[first.ID]; c != nil && step.meanwhile != nil {
					step.meanwhile(c)
				}
				return nil
			})
			got, err := asksFor(ctx, a, loop, "send", `{ session = "`+first.ID+`", `+step.options+` }`)
			if err != nil {
				return err
			}
			if got.Status != step.status || got.Run != first.Run {
				return fmt.Errorf("%s: %+v", step.status, got)
			}
		}
		got, err := asksFor(ctx, a, loop, "stop", `{ session = "`+first.ID+`" }`)
		if err != nil || got.Status != "stopping" {
			return fmt.Errorf("stop: %+v %w", got, err)
		}
		if err := settled(ctx, loop, func() bool { return len(a.background) == 0 }); err != nil {
			return err
		}
		if got, err = asksFor(ctx, a, loop, "stop", `{ session = "`+first.ID+`" }`); err != nil || got.Status != "resting" {
			return fmt.Errorf("stop again: %+v %w", got, err)
		}
		saved, err := a.Store.Load(first.ID)
		if err != nil || saved.Run.Reason != "stopped" || saved.Run.Error != "stopped by crew" || !strings.Contains(saved.Draft, "decide first") {
			return fmt.Errorf("saved %+v draft %q %w", saved.Run, saved.Draft, err)
		}
		return nil
	})
}

// TestAConversationIsRefusedToAPackage says why under a code, and leaves nothing behind.
func TestAConversationIsRefusedToAPackage(t *testing.T) {
	a := pluginFixture(t, crew)
	heldOpen(a, "take your time")
	create := `{ label = "scout", text = "take your time" }`
	busy := session.New(a.Session.Model)
	busy.Parent = a.Session.ID
	away := session.New(a.Session.Model)
	away.Parent, away.Directory = session.ID(), a.Session.Directory
	if err := a.Store.Save(away); err != nil {
		t.Fatal(err)
	}
	if err := a.Store.Save(a.Session); err != nil {
		t.Fatal(err)
	}
	runWorkspace(t, a, nil, func(ctx context.Context, loop func(func() tea.Cmd)) error {
		for _, c := range []struct {
			name, kind, options, code string
			given                     func() (restore func())
		}{
			{"own prompt", "send", `{ session = "` + a.Session.ID + `", text = "x" }`, "refused", nil},
			{"own stop", "stop", `{ session = "` + a.Session.ID + `" }`, "refused", nil},
			{"unknown", "send", `{ session = "` + session.ID() + `", text = "x" }`, "not_found", nil},
			{"parent not open", "send", `{ session = "` + away.ID + `", text = "x" }`, "resting", nil},
			{"another parent", "create", `{ parent = "` + session.ID() + `", label = "scout", text = "x" }`, "resting", nil},
			{"loading", "create", create, "loading", func() func() { a.loading = true; return func() { a.loading = false } }},
			{"started by another", "create", create, "refused", func() func() {
				a.Session.Parent = session.ID()
				return func() { a.Session.Parent = "" }
			}},
			{"not saved", "create", create, "io", func() func() { return blockDraftSave(t, a, a.Session.ID) }},
			{"too many prompts", "send", `{ session = "` + busy.ID + `", text = "x" }`, "limit", func() func() {
				c := &conversation{Session: busy, busy: true, queued: slices.Repeat([]string{"x"}, maxQueued)}
				a.background = map[string]*conversation{busy.ID: c}
				return func() { a.background = nil }
			}},
			{"too many", "create", create, "limit", func() func() {
				a.background = map[string]*conversation{}
				for range maxBackground {
					s := session.New(a.Session.Model)
					a.background[s.ID] = &conversation{Session: s, busy: true}
				}
				return func() { a.background = nil }
			}},
		} {
			restore := func() {}
			loop(func() tea.Cmd {
				if c.given != nil {
					restore = c.given()
				}
				return nil
			})
			got, err := asksFor(ctx, a, loop, c.kind, c.options)
			loop(func() tea.Cmd { restore(); return nil })
			if err != nil || got.Code != c.code {
				return fmt.Errorf("%s: %+v %w", c.name, got, err)
			}
		}
		return nil
	})
	saved, err := a.Store.List()
	if err != nil || len(saved) != 2 || len(a.Session.Children) != 0 || len(a.background) != 0 {
		t.Fatalf("something is left: %d saved, %+v, %d run, %v", len(saved), a.Session.Children, len(a.background), err)
	}
}

// TestAnAgentOnScreenGoesOnThere when a package gives it a prompt, and what the user typed, opened and looked
// at is left alone.
func TestAnAgentOnScreenGoesOnThere(t *testing.T) {
	a := pluginFixture(t, crew)
	heldOpen(a, "never")
	own := a.shown
	runWorkspace(t, a, nil, func(ctx context.Context, loop func(func() tea.Cmd)) error {
		first, err := asksFor(ctx, a, loop, "create", `{ label = "scout", text = "look" }`)
		if err != nil {
			return err
		}
		if err := settled(ctx, loop, func() bool { return len(a.background) == 0 }); err != nil {
			return err
		}
		loop(func() tea.Cmd {
			cmd := a.watch("scout")
			a.Prompt.Set("half a line")
			a.follow = false
			return cmd
		})
		send := "ask send { session = \"" + first.ID + "\", text = \"and then?\" }"
		loop(func() tea.Cmd { cmd := a.runCommand(send); a.editing = true; return cmd })
		if err := settled(ctx, loop, func() bool { return crewSaid(a).Code == "busy" }); err != nil {
			return fmt.Errorf("over an editor: %+v %w", crewSaid(a), err)
		}
		loop(func() tea.Cmd { a.editing = false; return nil })
		help := &menu{Kind: "help", Title: "help"}
		loop(func() tea.Cmd {
			cmd := a.runCommand(send)
			a.popup = help
			return cmd
		})
		if err := settled(ctx, loop, func() bool { return crewSaid(a).Status == "started" }); err != nil {
			return err
		}
		var kept, moved bool
		loop(func() tea.Cmd { kept, moved, a.popup = a.popup == help, a.follow, nil; return nil })
		if !kept || moved {
			return fmt.Errorf("the dialog is there: %t, the view moved: %t", kept, moved)
		}
		if err := settled(ctx, loop, func() bool { return len(a.background) == 0 && len(a.Session.Messages) == 4 }); err != nil {
			return err
		}
		if a.Session.ID != first.ID || a.home != own || a.conversation != a.shown || a.Prompt.String() != "half a line" {
			return fmt.Errorf("on screen is %s with %q", a.Session.Label, a.Prompt.String())
		}
		return nil
	})
}

// TestTheRunOfAPackageIsKeptApartFromTheUsers so that nobody is told of what the user asked an agent, and a run
// that was cut off shows as one.
func TestTheRunOfAPackageIsKeptApartFromTheUsers(t *testing.T) {
	a := pluginFixture(t, crew)
	seen := heldOpen(a, "take your time")
	runWorkspace(t, a, nil, func(ctx context.Context, loop func(func() tea.Cmd)) error {
		first, err := asksFor(ctx, a, loop, "create", `{ label = "scout", text = "look" }`)
		if err != nil {
			return err
		}
		if err := settled(ctx, loop, func() bool { return len(a.background) == 0 }); err != nil {
			return err
		}
		loop(func() tea.Cmd { a.watch("scout"); return a.tell("take your time") })
		if err := sent(ctx, seen, "take your time"); err != nil {
			return err
		}
		woken := 0
		loop(func() tea.Cmd { woken = len(holding(a.background[first.ID].Session, userSpeaks)); return nil })
		if woken != 1 {
			return fmt.Errorf("the agent is told %d times that the user speaks", woken)
		}
		runs := func() (current string, saved session.Run) {
			loop(func() tea.Cmd { current = a.background[first.ID].run; return nil })
			s, err := a.Store.Load(first.ID)
			if err == nil && s.Run != nil {
				saved = *s.Run
			}
			return current, saved
		}
		if current, saved := runs(); current != "" || saved.ID != first.Run || saved.Reason != "replied" {
			return fmt.Errorf("the user's own: %q %+v", current, saved)
		}
		got, err := asksFor(ctx, a, loop, "send", `{ session = "`+first.ID+`", text = "later" }`)
		if err != nil {
			return err
		}
		if current, saved := runs(); current != got.Run || got.Run == first.Run || saved.ID != got.Run || saved.Reason != "" {
			return fmt.Errorf("the package's: %q %+v %+v", current, saved, got)
		}
		return nil
	})
}

// TestAPromptIsKeptUntilItIsSent as unsent text of the conversation, behind what the user left there.
func TestAPromptIsKeptUntilItIsSent(t *testing.T) {
	a := pluginFixture(t, crew)
	h := &preparing{}
	a.begin = h.hook
	runWorkspace(t, a, nil, func(ctx context.Context, loop func(func() tea.Cmd)) error {
		got, err := asksFor(ctx, a, loop, "create", `{ label = "scout", text = "look" }`)
		if err != nil {
			return err
		}
		if saved, err := a.Store.Load(got.ID); err != nil || saved.Draft != "look" || saved.Run.Reason != "" || len(saved.Messages) != 0 {
			return fmt.Errorf("saved %+v %w", saved, err)
		}
		return nil
	})
	s := session.Session{Draft: "the user's"}
	if keepDraft(&s, conversationSpec{Prompt: "look"}) != nil || s.Draft != "the user's" {
		t.Fatalf("the user's words are lost: %q", s.Draft)
	}
}

// TestAFailureIsToldByWhoAskedForTheWork and by wraith when that package is gone.
func TestAFailureIsToldByWhoAskedForTheWork(t *testing.T) {
	for _, by := range []string{"crew", "gone"} {
		a := pluginFixture(t, crew)
		a.begin = failing
		spec := conversationSpec{Prompt: "look", Label: "scout", run: &session.Run{By: by, ID: session.ID()}}
		c, _, err := a.startConversation(spec, nil)
		if err != nil {
			t.Fatal(err)
		}
		a.notice = ""
		pump(t, a, "the end", func() bool { return c.ended })
		if said := a.notice != ""; said != (by == "gone") || c.Session.Run.Reason != "failed" || !strings.Contains(c.Session.Run.Error, "cannot be read") {
			t.Errorf("%s: %q %+v", by, a.notice, c.Session.Run)
		}
	}
}

// TestACompactionKeepsWhatCameMeanwhile when it replaces the conversation: the agents it started, and the work a
// package gave it.
func TestACompactionKeepsWhatCameMeanwhile(t *testing.T) {
	a := pluginFixture(t, crew)
	heldOpen(a, "never")
	said := []session.Message{{Role: "user", Content: "x"}, {Role: "assistant", Content: "y"}}
	a.Session.Messages = slices.Clone(said)
	c := &conversation{Session: session.New(a.Session.Model), Client: a.Client, Info: a.Info, Variables: a.Variables, told: -1, busy: true, compacting: true}
	c.Session.Parent, c.Session.Provider, c.Session.Directory, c.Session.Messages = a.Session.ID, a.Session.Provider, a.Session.Directory, said
	runWorkspace(t, a, nil, func(ctx context.Context, loop func(func() tea.Cmd)) error {
		var root, agent session.Session
		loop(func() tea.Cmd {
			root, agent = a.Session.Clone(), c.Session.Clone()
			a.busy, a.compacting = true, true
			a.background = map[string]*conversation{c.Session.ID: c}
			return nil
		})
		given, err := asksFor(ctx, a, loop, "send", `{ session = "`+c.Session.ID+`", text = "later" }`)
		if err != nil {
			return err
		}
		if _, err := asksFor(ctx, a, loop, "create", `{ label = "scout", text = "look" }`); err != nil {
			return err
		}
		loop(func() tea.Cmd {
			return tea.Batch(a.finishCompact(compactMsg{a.shown, root, "", nil}), a.within(c, func() tea.Cmd {
				return a.finishCompact(compactMsg{c, agent, "", nil})
			}))
		})
		if err := settled(ctx, loop, func() bool { return len(a.background) == 0 }); err != nil {
			return err
		}
		children := 0
		loop(func() tea.Cmd { children = len(a.Session.Children); return nil })
		saved, err := a.Store.Load(c.Session.ID)
		if err != nil || saved.Run == nil || saved.Run.ID != given.Run || saved.Run.Reason != "replied" || children != 1 {
			return fmt.Errorf("run %+v of %+v, %d agents, %w", saved.Run, given, children, err)
		}
		return nil
	})
}

// TestAConversationOutlivesThePackageThatStartedIt goes on when that is unloaded.
func TestAConversationOutlivesThePackageThatStartedIt(t *testing.T) {
	a := pluginFixture(t, crew+`
wraith.commands.create("drop", function() wraith.plugins.unload("crew") end)`)
	seen := heldOpen(a, "take your time")
	runWorkspace(t, a, nil, func(ctx context.Context, loop func(func() tea.Cmd)) error {
		first, err := asksFor(ctx, a, loop, "create", `{ label = "scout", text = "take your time" }`)
		if err != nil {
			return err
		}
		if err := sent(ctx, seen, "take your time"); err != nil {
			return err
		}
		loop(func() tea.Cmd { return a.runCommand("drop") })
		if err := settled(ctx, loop, func() bool { return !a.plugins.Surfaces().Loaded("crew") }); err != nil {
			return err
		}
		goes := false
		loop(func() tea.Cmd { c := a.background[first.ID]; goes = c != nil && c.busy && c.ending == ""; return nil })
		if !goes {
			return fmt.Errorf("it ended with the package")
		}
		return nil
	})
}

// TestAPackageHearsWhatConversationsDo from the first request to the end, and of each end.
func TestAPackageHearsWhatConversationsDo(t *testing.T) {
	a := pluginFixture(t, crew+`
wraith.events.on("conversations_changed", function(ctx)
 local seen = {}
 for _, c in ipairs(ctx.data.items) do
  seen[#seen + 1] = table.concat({ c.label, c.state, c.phase, tostring(c.on_screen), c.messages, c.started_ms and "begun" or "" }, "/")
 end
 table.sort(seen)
 local ends = {}
 for _, r in ipairs(ctx.data.rested) do
  ends[#ends + 1] = table.concat({ r.id, r.parent, r.run, r.reason, r.error or "", tostring(r.answered), r.messages }, "/")
 end
 wraith.status.set("open", { text = table.concat(seen, " ") })
 if #ends > 0 then wraith.status.set("rested", { text = table.concat(ends, " ") }) end
end)`)
	seen := heldOpen(a, "take your time")
	said := func(key string) string {
		for _, values := range a.statusValues {
			if value, ok := values[key]; ok {
				return value.Text
			}
		}
		return ""
	}
	runWorkspace(t, a, nil, func(ctx context.Context, loop func(func() tea.Cmd)) error {
		reads := func(key, want string) error {
			got := ""
			if err := settled(ctx, loop, func() bool { got = said(key); return got == want }); err != nil {
				return fmt.Errorf("%s reads %q, not %q", key, got, want)
			}
			return nil
		}
		first, err := asksFor(ctx, a, loop, "create", `{ label = "scout", text = "take your time" }`)
		if err != nil {
			return err
		}
		if err := sent(ctx, seen, "take your time"); err != nil {
			return err
		}
		if err := reads("open", "/resting//true/0/ scout/working/connecting/false/1/begun"); err != nil {
			return err
		}
		loop(func() tea.Cmd {
			c := a.background[first.ID]
			c.held = &question{label: "edit notes.txt", open: func() tea.Cmd { return nil }}
			a.lastKey = time.Now().Add(time.Hour)
			return nil
		})
		if err := reads("open", "/resting//true/0/ scout/asking/connecting/false/1/begun"); err != nil {
			return err
		}
		loop(func() tea.Cmd { a.background[first.ID].held = nil; return nil })
		if _, err := asksFor(ctx, a, loop, "stop", `{ session = "`+first.ID+`" }`); err != nil {
			return err
		}
		if err := reads("rested", first.ID+"/"+a.Session.ID+"/"+first.Run+"/stopped/stopped by crew/false/1"); err != nil {
			return err
		}
		return reads("open", "/resting//true/0/")
	})
}

// TestAPackageHearsThatTheUserWritesToAConversation that works and to one at rest, and which one is on screen.
func TestAPackageHearsThatTheUserWritesToAConversation(t *testing.T) {
	a := pluginFixture(t, crew+`
wraith.requests.before("speaks", function(ctx)
 local notices = {}
 if ctx.data.direct then notices[1] = { text = "the user is in " .. ctx.status.label } end
 wraith.invocation.finish(ctx.invocation.id, { notices = notices })
end)`)
	release := make(chan struct{})
	seen := modelCalls(a, func(all string) string {
		if !strings.Contains(all, "and now") {
			<-release
		}
		return "noted"
	})
	var last string
	runWorkspace(t, a, nil, func(ctx context.Context, loop func(func() tea.Cmd)) error {
		first, err := asksFor(ctx, a, loop, "create", `{ label = "scout", text = "take your time" }`)
		if err != nil {
			return err
		}
		writes := func(text string) {
			loop(func() tea.Cmd {
				a.resume(first.ID)
				a.Prompt.Set(text)
				return a.submit()
			})
		}
		rests := func() bool { return len(a.background) == 0 }
		if err := sent(ctx, seen, "take your time"); err != nil {
			return err
		}
		writes("and now")
		close(release)
		if err := settled(ctx, loop, rests); err != nil {
			return err
		}
		writes("once more")
		return settled(ctx, loop, func() bool { return rests() && len(a.shown.Session.Messages) > 6 })
	})
	for _, m := range a.shown.Session.Messages {
		if m.Content != userSpeaks {
			last += m.Role + ": " + m.Content + "\n"
		}
	}
	want := "user: take your time\nassistant: noted\nnotice: the user is in scout\nuser: and now\nassistant: noted\nnotice: the user is in scout\nuser: once more\nassistant: noted\n"
	if last != want {
		t.Fatalf("the conversation reads\n%s\nnot\n%s", last, want)
	}
}

// TestEveryEndIsToldOnce also when a conversation rests twice before a package can listen.
func TestEveryEndIsToldOnce(t *testing.T) {
	a := pluginFixture(t, crew)
	a.observeWorkspaceServices()
	a.flushWorkspaceEvents()
	for _, reason := range []string{"failed", "replied"} {
		a.noteRest(conversationReport{Session: "one", Reason: reason, Notice: "why", Reply: "text"})
	}
	a.observeWorkspaceServices()
	if a.workspaceEvents.pending["conversations_changed"] == nil {
		t.Fatal("nobody is told of the ends")
	}
	ends := slices.Clone(a.workspaceEvents.rested)
	if len(ends) != 2 || ends[0].(map[string]any)["error"] != "why" || ends[1].(map[string]any)["error"] != nil {
		t.Fatalf("kept %+v", ends)
	}
	a.flushWorkspaceEvents()
	a.observeWorkspaceServices()
	if len(a.workspaceEvents.rested) != 0 || a.workspaceEvents.pending["conversations_changed"] != nil {
		t.Fatalf("told again: %+v", a.workspaceEvents.rested)
	}
}
