package ui

import (
	"context"
	"errors"
	"fmt"
	"io"
	"slices"
	"strings"
	"testing"
	"time"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/erdajt/wraith/internal/config"
	"github.com/erdajt/wraith/internal/contextual"
	"github.com/erdajt/wraith/internal/ollama"
	"github.com/erdajt/wraith/internal/provider"
	"github.com/erdajt/wraith/internal/session"
	"github.com/erdajt/wraith/internal/variables"
)

type transportDone struct{ err error }
type transportProgram struct {
	app  *App
	work func() error
	err  error
}

func (p *transportProgram) Init() tea.Cmd {
	return tea.Batch(p.app.watchPluginInvocations(p.app.plugins), p.app.startPluginResources(), func() tea.Msg { return transportDone{p.work()} })
}
func (p *transportProgram) View() string { return "" }
func (p *transportProgram) Update(msg tea.Msg) (tea.Model, tea.Cmd) {
	if done, ok := msg.(transportDone); ok {
		p.err = done.err
		return p, tea.Quit
	}
	_, cmd := p.app.Update(msg)
	return p, cmd
}

// runTransport exercises worker calls against the actual actor and application message loop.
func runTransport(t *testing.T, a *App, work func() error) error {
	t.Helper()
	ctx, cancel := context.WithTimeout(t.Context(), 3*time.Second)
	defer cancel()
	model := &transportProgram{app: a, work: work}
	program := tea.NewProgram(model, tea.WithContext(ctx), tea.WithInput(nil), tea.WithOutput(io.Discard), tea.WithoutRenderer(), tea.WithoutSignalHandler())
	if _, err := program.Run(); err != nil {
		t.Fatalf("transport did not finish: %v; %s", err, a.notice)
	}
	return model.err
}

func TestLuaProviderDiscoveryStreamingAndNativeActions(t *testing.T) {
	a := pluginFixture(t, `assert(wraith.capabilities.provider_drafts)
wraith.providers.register("custom", {
	models = function(ctx)
		wraith.invocation.finish(ctx.invocation.id, { { name = "local", size = 123 } })
	end,
	show = function(ctx)
		assert(ctx.data.model == "local")
		wraith.invocation.finish(
			ctx.invocation.id,
			{ context_window = 32768, capabilities = { "tools" }, thinking = { values = { false, true }, default = false } }
		)
	end,
	chat = function(ctx)
		local id = ctx.invocation.id
		local text = wraith.json.encode(ctx.data)
		assert(not text:find("private.example", 1, true))
		assert(text:find("wraith::TARGET", 1, true))
		assert(ctx.data.tools[1]["function"].name == "request_command")
		wraith.invocation.emit(
			id,
			{ thinking = "checking", draft = { name = "request_command", arguments = '{"reason":"inspect",' } }
		)
		wraith.process.start({ argv = { "/bin/sh", "-c", "printf ready" } }, function(next)
			if next.resource.final then
				assert(next.invocation.id == id)
				local output = wraith.process.output(next.resource.id).data
				wraith.invocation.finish(
					id,
					{
						content = output,
						draft = { arguments = '"command":"printf wraith::TARGET"}' },
						calls = {
							{ name = "request_command", arguments = { command = "printf wraith::TARGET", reason = "inspect" } },
						},
						prompt_tokens = 40,
						output_tokens = 12,
					}
				)
			end
		end)
	end,
})`)
	a.Config.Provider = "custom"
	a.Config.Providers["custom"] = config.Provider{Kind: "plugin", Model: "local"}
	a.Variables = variables.NewSnapshot([]variables.Entry{{Name: "TARGET", Value: "private.example"}}, nil)
	client := a.providerClient(a.Config)
	var models []ollama.Model
	var info ollama.Info
	var response ollama.Response
	var streamed strings.Builder
	var drafts [][]ollama.CallDelta
	err := runTransport(t, a, func() (err error) {
		models, err = client.Models(t.Context())
		if err != nil {
			return err
		}
		info, err = client.Show(t.Context(), "local")
		if err != nil {
			return err
		}
		response, err = client.ChatWithRepair(t.Context(), ollama.Request{Model: "local", Offers: a.offers(), Policy: contextual.Policy("agent"), Capabilities: info.Capabilities, Options: ollama.Options{Context: 32768}, Messages: []session.Message{{Role: "user", Content: "inspect private.example"}}}, func(update provider.StreamUpdate) {
			streamed.WriteString(update.Chunk.Message.Content)
			if len(update.Chunk.Calls) > 0 {
				t.Error("streamed an executable call")
			}
			if len(update.Chunk.Drafts) > 0 {
				drafts = append(drafts, update.Chunk.Drafts)
			}
		})
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
	if len(response.Drafts) != 0 || len(drafts) != 2 || !slices.Equal(drafts[0], []ollama.CallDelta{{Name: "request_command", Arguments: `{"reason":"inspect",`}}) || !slices.Equal(drafts[1], []ollama.CallDelta{{Arguments: `"command":"printf wraith::TARGET"}`}}) {
		t.Fatalf("drafts were lost, mutated or retained in final response: %+v, %+v", drafts, response)
	}
	if len(response.Calls) != 1 {
		t.Fatalf("the call was lost: %+v", response)
	}
	command, err := contextual.Command(response.Calls[0])
	if err != nil || command == nil || command.Command != "printf wraith::TARGET" || response.Message.Content != "ready" || response.Message.Thinking != "checking" || response.PromptCount != 40 || len(models) != 1 || models[0].Name != "local" || info.ContextWindow != 32768 || streamed.String() != response.Message.Content {
		t.Fatalf("provider contract mismatch: models=%+v info=%+v response=%+v streamed=%q command=%+v err=%v", models, info, response, streamed.String(), command, err)
	}
}

// TestLuaProviderTakesEarlierCallsAsCallsWhenItAsks gives a provider that asked for it each answered call as a call
// with its tool result, leaves one that did not ask on the stored text, and reads what a list says of a model.
func TestLuaProviderTakesEarlierCallsAsCallsWhenItAsks(t *testing.T) {
	a := pluginFixture(t, `local function provider(calls)
 return {
  calls=calls,
  models=function(ctx) wraith.invocation.finish(ctx.invocation.id,{{name="local",label="Local One",context_window=65536,thinking={values={"low","high"}}}}) end,
  show=function(ctx) wraith.invocation.finish(ctx.invocation.id,{context_window=65536,capabilities={"tools"}}) end,
  chat=function(ctx)
   local messages=ctx.data.messages
   local called,answered=messages[#messages-1],messages[#messages]
   local right
   if calls then
    right=called.role=="assistant" and called.call.name=="request_command" and called.call.arguments.command=="printf ready"
     and answered.role=="tool" and answered.call.id==called.call.id and answered.content:find("ready",1,true)~=nil
   else
    right=called.call==nil and answered.call==nil and answered.role=="user"
   end
   wraith.invocation.finish(ctx.invocation.id,{content=right and "done" or wraith.json.encode(messages),reason="stop"})
  end,
 }
end
wraith.providers.register("replaying",provider(true))
wraith.providers.register("plain",provider(false))`)
	request := &session.Call{ID: "call_a", Name: "request_command", Arguments: []byte(`{"command":"printf ready","reason":"check"}`)}
	history := []session.Message{{Role: "user", Content: "print it"}, {Role: "assistant", Call: request}, {Role: "user", Automated: true, Call: &session.Call{ID: "call_a"}, Content: "ready"}}
	err := runTransport(t, a, func() error {
		for _, name := range []string{"replaying", "plain"} {
			c := a.Config
			c.Provider, c.Providers = name, map[string]config.Provider{name: {Kind: "plugin", Model: "local"}}
			client := a.providerClient(c)
			models, err := client.Models(t.Context())
			if err != nil || len(models) != 1 || models[0].Label != "Local One" || models[0].Context != 65536 || len(models[0].Thinking.Values) != 2 {
				return fmt.Errorf("%s lists %+v: %v", name, models, err)
			}
			reply, err := client.ChatWithRepair(t.Context(), ollama.Request{Model: "local", Offers: a.offers(), Policy: contextual.Policy("agent"), Capabilities: []string{"tools"}, Options: ollama.Options{Context: 32768}, Messages: history}, nil)
			if err != nil || reply.Message.Content != "done" {
				return fmt.Errorf("%s read its history as %s: %v", name, reply.Message.Content, err)
			}
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
}

func TestLuaProviderMalformedResponseAndFailureStayVisible(t *testing.T) {
	for _, test := range []struct {
		body         string
		unadvertised bool
		drafts       int
	}{
		{body: `wraith.invocation.finish(ctx.invocation.id,wraith.json.null)`},
		{body: `wraith.invocation.finish(ctx.invocation.id,{content="bad",unknown=true})`},
		{body: `wraith.invocation.emit(ctx.invocation.id,{calls={{name="request_command",arguments={}}}})`},
		{body: `wraith.invocation.fail(ctx.invocation.id,"backend unavailable")`},
		{body: `wraith.invocation.finish(ctx.invocation.id,{calls={{name="request_command",arguments={}}},reason="length"})`},
		{body: `wraith.invocation.emit(ctx.invocation.id,{draft={name="request_command"}})`, unadvertised: true},
		{body: `wraith.invocation.emit(ctx.invocation.id,{draft=true})`},
		{body: `wraith.invocation.emit(ctx.invocation.id,{draft={arguments={}}})`},
		{body: `wraith.invocation.emit(ctx.invocation.id,{draft={name=123}})`},
		{body: `wraith.invocation.emit(ctx.invocation.id,{draft={unknown=true}})`},
		{body: `for i=1,2 do wraith.invocation.emit(ctx.invocation.id,{draft={name=string.rep("a",65)}}) end`, drafts: 1},
		{body: `for i=1,2 do wraith.invocation.emit(ctx.invocation.id,{draft={arguments=string.rep("a",131073)}}) end`, drafts: 1},
	} {
		t.Run(test.body, func(t *testing.T) {
			a := pluginFixture(t, `wraith.providers.register("custom",{models=function() end,show=function() end,chat=function(ctx) `+test.body+`; wraith.invocation.finish(ctx.invocation.id,{content="finished"}) end})`)
			adapter := &luaProvider{runtime: a.plugins, definition: a.pluginManifest.Providers[0]}
			var response ollama.Response
			request := ollama.Request{Model: "local", Tools: []ollama.Tool{{Type: "function", Function: ollama.Function{Name: "request_command"}}}}
			if test.unadvertised {
				request.Tools = nil
			}
			drafts := 0
			err := runTransport(t, a, func() (err error) {
				response, err = adapter.Chat(t.Context(), request, func(chunk ollama.Response) {
					drafts += len(chunk.Drafts)
					if len(chunk.Calls) > 0 {
						t.Error("streamed an executable call")
					}
				})
				return err
			})
			if err == nil || len(response.Calls) > 0 || drafts != test.drafts {
				t.Fatalf("invalid response accepted: %+v, drafts=%d want %d, %v", response, drafts, test.drafts, err)
			}
		})
	}
}

func TestLuaProviderDraftCompatibility(t *testing.T) {
	t.Run("cutoff", func(t *testing.T) {
		a := pluginFixture(t, `wraith.providers.register("custom", {
	models = function() end,
	show = function() end,
	chat = function(ctx)
		wraith.invocation.finish(
			ctx.invocation.id,
			{ draft = { name = "request_command", arguments = '{"command":"' }, reason = "length" }
		)
	end,
})`)
		adapter := &luaProvider{runtime: a.plugins, definition: a.pluginManifest.Providers[0]}
		var chunks []ollama.Response
		err := runTransport(t, a, func() error {
			response, err := adapter.Chat(t.Context(), ollama.Request{Tools: []ollama.Tool{{Type: "function", Function: ollama.Function{Name: "request_command"}}}}, func(chunk ollama.Response) { chunks = append(chunks, chunk) })
			if err == nil && (!response.Done || response.Reason != "length" || len(response.Calls) != 0 || len(response.Drafts) != 0) {
				return fmt.Errorf("invalid cutoff response: %+v", response)
			}
			return err
		})
		if err != nil || len(chunks) != 1 || !chunks[0].Done || chunks[0].Reason != "length" || len(chunks[0].Calls) != 0 || !slices.Equal(chunks[0].Drafts, []ollama.CallDelta{{Name: "request_command", Arguments: `{"command":"`}}) {
			t.Fatalf("cutoff draft: %+v, %v", chunks, err)
		}
	})
	for _, advertised := range []bool{false, true} {
		t.Run(fmt.Sprint(advertised), func(t *testing.T) {
			a := pluginFixture(t, `wraith.providers.register("custom", {
	models = function() end,
	show = function() end,
	chat = function(ctx)
		wraith.invocation.emit(ctx.invocation.id, { draft = wraith.json.null })
		wraith.invocation.emit(ctx.invocation.id, { draft = { name = wraith.json.null, arguments = wraith.json.null } })
		wraith.invocation.emit(ctx.invocation.id, { draft = { name = "", arguments = "" } })
		wraith.invocation.finish(
			ctx.invocation.id,
			{ calls = { { name = "request_command", arguments = { command = "true" } } } }
		)
	end,
})`)
			adapter := &luaProvider{runtime: a.plugins, definition: a.pluginManifest.Providers[0]}
			request := ollama.Request{Model: "local"}
			if advertised {
				request.Tools = []ollama.Tool{{Type: "function", Function: ollama.Function{Name: "request_command"}}}
			}
			var drafts []ollama.CallDelta
			err := runTransport(t, a, func() error {
				response, err := adapter.Chat(t.Context(), request, func(chunk ollama.Response) { drafts = append(drafts, chunk.Drafts...) })
				if err == nil && (len(response.Calls) != 1 || len(response.Drafts) != 0) {
					return fmt.Errorf("invalid final response: %+v", response)
				}
				return err
			})
			if err != nil || advertised && !slices.Equal(drafts, []ollama.CallDelta{{Name: "request_command", Arguments: `{"command":"true"}`}}) || !advertised && len(drafts) != 0 {
				t.Fatalf("fallback drafts: %+v, %v", drafts, err)
			}
		})
	}
}

func TestLuaProviderDiscoveryRejectsWrongContainers(t *testing.T) {
	for _, value := range []string{"wraith.json.null", "true", "123"} {
		t.Run(value, func(t *testing.T) {
			a := pluginFixture(t, `local function reply(ctx) wraith.invocation.finish(ctx.invocation.id,`+value+`) end
wraith.providers.register("custom",{models=reply,show=reply,chat=reply})`)
			adapter := &luaProvider{runtime: a.plugins, definition: a.pluginManifest.Providers[0]}
			err := runTransport(t, a, func() error {
				if _, err := adapter.Models(t.Context()); err == nil {
					return errors.New("invalid models container accepted")
				}
				if _, err := adapter.Show(t.Context(), "local"); err == nil {
					return errors.New("invalid model metadata container accepted")
				}
				return nil
			})
			if err != nil {
				t.Fatal(err)
			}
		})
	}
}
