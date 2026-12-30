package ui

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"
	"testing"
	"time"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/erdajt/wraith/internal/ollama"
	"github.com/erdajt/wraith/internal/plugin"
	"github.com/erdajt/wraith/internal/session"
)

// checkingGate lets a call run when the model says it is safe, and says what it was told otherwise.
const checkingGate = `
asked = nil
wraith.gates.add("check", function(ctx)
 local id, on = ctx.invocation.id, ctx.data.arguments.key
 asked = wraith.model.ask({ messages = { { role = "system", content = "judge" }, { role = "user", content = "may it look up " .. on .. "?" } },
  format = "json", max_tokens = 64, timeout_ms = on == "late" and 30 or 60000 }, function(answer)
  local said = answer.data
  if said.ok and said.result.text == "safe" and not said.result.cut then return wraith.invocation.finish(id, { decision = "allow" }) end
  local text = said.ok and said.result.text .. (said.result.cut and " (cut)" or "") or said.error.code .. ": " .. said.error.message
  if text:find("other.example", 1, true) then text = "a private value" end
  wraith.invocation.finish(id, { decision = "deny", text = "the check said " .. text })
 end)
end)
wraith.events.on("check.cancel", function() wraith.workspace.cancel(asked) end)
wraith.events.on("check.gone", function() wraith.gates.remove("check") end)
wraith.commands.create("ask", function(ctx)
 wraith.model.ask({ messages = { { role = "user", content = "hello" } }, max_tokens = 8 }, function(answer) wraith.notify("model: " .. (answer.data.ok and answer.data.result.text or answer.data.error.code)) end)
end, "ask the model")
`

// advised is a conversation whose calls a package lets the model judge. judge answers that question alone.
func advised(t *testing.T, judge func(*http.Request, ollama.Request) (string, error)) (*App, chan ollama.Request) {
	t.Helper()
	a := packaged(t)
	loadPlugins(t, a, gatedTools+checkingGate)
	a.Client = a.providerClient(a.Config)
	requests := make(chan ollama.Request, 32)
	a.Client.HTTP.Transport = transport(func(r *http.Request) (*http.Response, error) {
		var body ollama.Request
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
			return nil, err
		}
		if !strings.Contains(body.Messages[len(body.Messages)-1].Content, "may it look up") && len(body.Messages) > 2 {
			return response(`{"done":true,"message":{"role":"assistant","content":"noted"}}`), nil
		}
		requests <- body
		said, err := judge(r, body)
		if err != nil {
			return nil, err
		}
		if status, failed := strings.CutPrefix(said, "500 "); failed {
			return &http.Response{StatusCode: 500, Body: io.NopCloser(strings.NewReader(status)), Header: http.Header{}}, nil
		}
		content, _ := json.Marshal(strings.TrimSuffix(said, " …"))
		reason := "stop"
		if strings.HasSuffix(said, " …") {
			reason = "length"
		}
		return response(`{"done":true,"done_reason":"` + reason + `","message":{"role":"assistant","content":` + string(content) + `}}`), nil
	})
	return a, requests
}

// TestAGateLetsTheModelJudge puts a package's question to the model beside the conversation: the answer decides the
// call, nothing of it is saved, and private values stay out of what is sent, what comes back and what went wrong.
func TestAGateLetsTheModelJudge(t *testing.T) {
	for said, told := range map[string]string{
		"safe": "value of wraith::TARGET", "unsafe": "the check said unsafe", "safe …": "the check said safe (cut)", "reach other.example": "the check said reach wraith::TARGET",
		"500 no route to other.example": "the check said provider: ",
	} {
		t.Run(said, func(t *testing.T) {
			a, requests := advised(t, func(*http.Request, ollama.Request) (string, error) { return said, nil })
			a.runCommand("env set TARGET=other.example")
			a.popup = nil
			cmd, id := makes(a, "lookup", `{"key":"wraith::TARGET"}`)
			runWorkspace(t, a, cmd, func(ctx context.Context, loop func(func() tea.Cmd)) error {
				return settled(ctx, loop, func() bool { return len(answersTo(a.Session, id)) == 1 && a.taken() == nil && !a.busy })
			})
			if len(requests) != 1 {
				t.Fatalf("%d requests", len(requests))
			}
			sent := <-requests
			if len(sent.Tools) != 0 || sent.Format != "json" || sent.Options.Predict != 64 || len(sent.Messages) != 2 || sent.Messages[1].Content != "may it look up wraith::TARGET?" || sent.Model != a.Session.Model || sent.Options.Context != a.contextLimit() {
				t.Fatalf("sent %+v", sent)
			}
			answer := answersTo(a.Session, id)[0].Content
			saved, err := json.Marshal(a.Session)
			if err != nil || !strings.Contains(answer, told) || strings.Contains(answer, "other.example") || strings.Contains(string(saved), "may it look up") {
				t.Fatalf("told %q, %v", answer, err)
			}
		})
	}
}

// TestAQuestionToTheModelEndsWithItsReason closes the request when nobody waits for it any more, and says why there is no
// answer when somebody does.
func TestAQuestionToTheModelEndsWithItsReason(t *testing.T) {
	for name, c := range map[string]struct {
		key, told string
		act       func(a *App) tea.Cmd
	}{
		"late":      {key: "late", told: "deadline: "},
		"cancelled": {told: "cancelled: ", act: func(a *App) tea.Cmd { return a.callPluginData("", "check.cancel", "", nil, nil) }},
		"stopped":   {told: "stopped", act: func(a *App) tea.Cmd { a.interrupt(); return nil }},
		"gone":      {told: "check", act: func(a *App) tea.Cmd { return a.callPluginData("", "check.gone", "", nil, nil) }},
		"reloaded":  {told: "", act: func(a *App) tea.Cmd { a.reconcileWorkspaceQueries(true); a.interrupt(); return nil }},
	} {
		t.Run(name, func(t *testing.T) {
			closed := make(chan struct{}, 1)
			a, requests := advised(t, func(r *http.Request, _ ollama.Request) (string, error) {
				<-r.Context().Done()
				closed <- struct{}{}
				return "", r.Context().Err()
			})
			if c.key == "" {
				c.key = "alpha"
			}
			cmd, id := makes(a, "lookup", `{"key":"`+c.key+`"}`)
			runWorkspace(t, a, cmd, func(ctx context.Context, loop func(func() tea.Cmd)) error {
				if c.act != nil {
					if err := settled(ctx, loop, func() bool { return len(a.pluginQueries) == 1 && !a.busy }); err != nil {
						return err
					}
					loop(func() tea.Cmd { return c.act(a) })
				}
				select {
				case <-closed:
				case <-ctx.Done():
					return errors.New("the request stayed open")
				}
				return settled(ctx, loop, func() bool { return a.taken() == nil && len(a.pluginQueries) == 0 && !a.busy })
			})
			if answers := answersTo(a.Session, id); len(answers) != 1 || !strings.Contains(answers[0].Content, c.told) || len(requests) != 1 {
				t.Fatalf("%d requests, answers %+v", len(requests), answers)
			}
		})
	}
}

// TestAQuestionGoesToTheModelOfItsConversation asks the agent's model about the agent's call, and the one on screen for
// everything else.
func TestAQuestionGoesToTheModelOfItsConversation(t *testing.T) {
	a, requests := advised(t, func(*http.Request, ollama.Request) (string, error) { return "safe", nil })
	agent, _, err := a.startConversation(conversationSpec{Prompt: "go"}, func(conversationReport) {})
	if err != nil {
		t.Fatal(err)
	}
	agent.Session.Model = "agent-model"
	query := plugin.WorkspaceQuery{Kind: askKind, Options: plugin.WorkspaceOptions{Messages: []plugin.AskMessage{{Role: "user", Content: "may it look up this?"}}, MaxTokens: 32}}
	for _, c := range []struct {
		thinks []any
		think  any
		room   int
	}{{[]any{true, false}, false, 32}, {[]any{"low", "high"}, "low", 32 + thinkingRoom}} {
		for _, asks := range []*conversation{agent, a.shown} {
			asks.Info.Thinking.Values = c.thinks
			query.Invocation = ""
			if asks == agent {
				query.Invocation = "of the agent"
				agent.calls = []*pendingCall{{taken: true, gating: gating{invocation: query.Invocation}}}
			}
			if message := a.askModel(&workspaceQueryState{query: query, context: t.Context()})().(workspaceQueryMsg); message.data["ok"] != true {
				t.Fatalf("%+v", message.data)
			}
			if sent := <-requests; sent.Model != asks.Session.Model || sent.Think != c.think || sent.Options.Predict != c.room {
				t.Fatalf("asked %s with thinking %v and %d tokens", sent.Model, sent.Think, sent.Options.Predict)
			}
		}
	}
}

// TestQuestionsToTheModelHaveTheirOwnRoom keeps slow models from holding up a package's reads, and says when nothing is
// sent.
func TestQuestionsToTheModelHaveTheirOwnRoom(t *testing.T) {
	a, _ := advised(t, func(r *http.Request, _ ollama.Request) (string, error) {
		<-r.Context().Done()
		return "", r.Context().Err()
	})
	ask := plugin.WorkspaceQuery{Kind: askKind, Options: plugin.WorkspaceOptions{TimeoutMS: 90000}}
	for limit, query := range map[time.Duration]plugin.WorkspaceQuery{90 * time.Second: ask, askTime: {Kind: askKind}, 10 * time.Second: {Kind: "jobs.list"}} {
		ctx, cancel := queryContext(query)
		if ends, _ := ctx.Deadline(); time.Until(ends).Round(time.Second) != limit {
			t.Fatalf("%+v ends in %s", query, time.Until(ends))
		}
		cancel()
	}
	a.pluginQueries = map[string]*workspaceQueryState{}
	for i := range maxQueries {
		if !a.queryRoom(plugin.WorkspaceQuery{Kind: "jobs.list"}) {
			t.Fatalf("no room for read %d", i)
		}
		a.pluginQueries[fmt.Sprint("read ", i)] = &workspaceQueryState{query: plugin.WorkspaceQuery{Kind: "jobs.list"}}
	}
	for i := range maxAsks {
		if !a.queryRoom(ask) {
			t.Fatalf("no room for ask %d", i)
		}
		a.pluginQueries[fmt.Sprint("ask ", i)] = &workspaceQueryState{query: ask}
	}
	if a.queryRoom(ask) || a.queryRoom(plugin.WorkspaceQuery{Kind: "jobs.list"}) {
		t.Fatal("no limit")
	}
	if delete(a.pluginQueries, "read 0"); !a.queryRoom(plugin.WorkspaceQuery{Kind: "jobs.list"}) {
		t.Fatal("the questions take the room of the reads")
	}

	a.pluginQueries = nil
	runWorkspace(t, a, func() tea.Msg { return nil }, func(ctx context.Context, loop func(func() tea.Cmd)) error {
		for range maxAsks + 1 {
			loop(func() tea.Cmd { return a.runCommand("ask") })
		}
		if err := settled(ctx, loop, func() bool { return a.notice == "model: limit" }); err != nil {
			return fmt.Errorf("%w: %s", err, a.notice)
		}
		loop(func() tea.Cmd {
			a.reconcileWorkspaceQueries(true)
			reason := "a package is missing"
			a.withheldFor.Store(&reason)
			return a.runCommand("ask")
		})
		return settled(ctx, loop, func() bool { return a.notice == "model: held" })
	})
}

// TestAGateHearsWhatTheUserAskedFor in the conversation that made the call, or in the one an agent works for. nobody
// else's words are among them, and a package hears them only while it decides.
func TestAGateHearsWhatTheUserAskedFor(t *testing.T) {
	a := packaged(t)
	loadPlugins(t, a, gatedTools+`
wraith.gates.add("check", function(ctx)
 local id = ctx.invocation.id
 wraith.sessions.words({}, function(said)
  wraith.invocation.finish(id, { decision = "deny", text = said.data.result.skipped .. " | " .. table.concat(said.data.result.words, " | ") })
 end)
end)
wraith.commands.create("words", function() wraith.sessions.words({}, function(said) wraith.prompt.set(said.data.error.code) end) end)`)
	a.Client = a.providerClient(a.Config)
	modelCalls(a, func(string) string { return "noted" })
	a.environmentCommand("set TARGET=private.example", false)
	a.popup = nil
	a.Session.Messages = []session.Message{
		{Role: "user", Content: "look at private.example"}, {Role: "assistant", Content: "an answer"}, {Role: "notice", Content: "a notice"},
		{Role: "user", Content: "an old notice", Evidence: &session.Evidence{Kind: "result"}},
	}
	for i := range 6 {
		a.Session.Messages = append(a.Session.Messages, session.Message{Role: "user", Content: fmt.Sprint(i, " ", strings.Repeat("w", 1900))})
	}
	agent := &conversation{Session: session.New(a.Session.Model), Client: a.Client, Info: a.Info, Variables: a.Variables, told: -1}
	agent.Session.Parent, agent.Session.Provider, agent.Session.Directory = a.Session.ID, a.Session.Provider, a.Session.Directory
	agent.Session.Messages = []session.Message{{Role: "user", Content: "what the assistant wrote"}}
	a.background = map[string]*conversation{agent.Session.ID: agent}

	made := map[*conversation]string{}
	start := func(c *conversation) tea.Cmd {
		return a.within(c, func() (cmd tea.Cmd) {
			cmd, made[c] = makes(a, "work", gatedCalls["work"])
			return cmd
		})
	}
	runWorkspace(t, a, tea.Batch(start(a.shown), start(agent), a.runCommand("words")), func(ctx context.Context, loop func(func() tea.Cmd)) error {
		return settled(ctx, loop, func() bool {
			return a.Prompt.String() == "refused" && len(answersTo(a.Session, made[a.shown])) == 1 && len(answersTo(agent.Session, made[agent])) == 1
		})
	})
	for c, id := range made {
		told := answersTo(c.Session, id)
		if !strings.HasPrefix(told[0].Content, "2 | look at wraith::TARGET | 2 www") {
			t.Fatalf("%.300s", told[0].Content)
		}
	}
}
