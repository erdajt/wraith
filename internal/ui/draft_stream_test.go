package ui

import (
	"context"
	"errors"
	"io"
	"net/http"
	"slices"
	"strings"
	"testing"
	"time"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/erdajt/wraith/internal/contextual"
	"github.com/erdajt/wraith/internal/modeltool"
	"github.com/erdajt/wraith/internal/ollama"
	"github.com/erdajt/wraith/internal/plugin"
	"github.com/erdajt/wraith/internal/session"
)

// draftsCommands lets an app draw a command while it is being written, as the package that runs commands has it.
func draftsCommands(a *App) *App {
	tools := slices.DeleteFunc(slices.Clone(a.pluginManifest.Tools), func(tool plugin.ToolDefinition) bool { return tool.Name == contextual.CommandTool })
	a.pluginManifest.Tools = append(tools, plugin.ToolDefinition{Name: contextual.CommandTool, Preview: plugin.ToolPreview{Subject: "/title", Text: "/command"}})
	return a
}

func TestDraftStreamRefreshesBeforeNativeCompletion(t *testing.T) {
	a := pluginFixture(t, `
wraith.plugins.load("wraith.approval", { mode = "manual" }, { name = "approval" })
wraith.plugins.load("wraith.command", {}, { name = "command" })`, commandRoots(t)...)
	a.Config.Provider, a.Session.Provider = "openai", "openai"
	profile := a.Config.Providers["openai"]
	profile.APIKey = "fixture"
	a.Config.Providers["openai"] = profile
	a.Config.Animations = false
	a.Client = a.providerClient(a.Config)
	chunks, written := make(chan string), make(chan struct{})
	opened := false
	a.Client.HTTP.Transport = transport(func(r *http.Request) (*http.Response, error) {
		if opened {
			return nil, errors.New("unexpected second request")
		}
		opened = true
		reader, writer := io.Pipe()
		stop := context.AfterFunc(r.Context(), func() { reader.CloseWithError(r.Context().Err()) })
		go func() {
			defer close(written)
			defer stop()
			defer writer.Close()
			for {
				select {
				case <-r.Context().Done():
					return
				case chunk, open := <-chunks:
					if !open {
						return
					}
					if _, err := io.WriteString(writer, "data: "+chunk+"\n\n"); err != nil {
						return
					}
				}
			}
		}()
		out := response("")
		out.Body = reader
		return out, nil
	})
	runWorkspace(t, a, nil, func(ctx context.Context, loop func(func() tea.Cmd)) error {
		if err := settled(ctx, loop, func() bool { return a.frame > 0 }); err != nil {
			return err
		}
		loop(func() tea.Cmd { a.Prompt.Set(strings.Repeat("earlier\n", 60) + "inspect a command"); return a.submit() })
		priorProse := ""
		var inspected *menu
		var inspectedReader *reader
		var request session.Call
		for i, chunk := range []string{
			`{"choices":[{"delta":{"content":"before\n","tool_calls":[{"index":0,"id":"one","function":{"name":"request_command","arguments":"{\"command\":\"printf "}}]}}]}`,
			`{"choices":[{"delta":{"tool_calls":[{"index":0,"function":{"arguments":"ready"}}]}}]}`,
			`{"choices":[{"delta":{"tool_calls":[{"index":0,"function":{"arguments":" now"}}]}}]}`,
			`{"choices":[{"delta":{"content":"after\n","tool_calls":[{"index":0,"function":{"arguments":" later\",\"reason\":\"check\"}"}}]}}]}`,
		} {
			select {
			case chunks <- chunk:
			case <-ctx.Done():
				return ctx.Err()
			}
			want := []string{`{"command":"printf `, `{"command":"printf ready`, `{"command":"printf ready now`, `{"command":"printf ready now later","reason":"check"}`}[i]
			if err := settled(ctx, loop, func() bool {
				return a.drafts != nil && len(a.drafts.sources) == 1 && a.drafts.sources[0].arguments == want && a.drafts.sources[0].projection.body == []string{"printf ", "printf ready", "printf ready now", "printf ready now later"}[i] && a.drafts.sources[0].projection.field == "/command"
			}); err != nil {
				return err
			}
			var failure error
			loop(func() tea.Cmd {
				if i == 0 {
					a.windowAction("v")
					a.focusWindow(1)
					a.View()
					up(a)
					priorProse = a.partial.Content
				} else if i == 1 {
					a.View()
					if a.partial.Content != priorProse || a.follow || a.offset != 0 || !a.unseen || !a.windows[2].follow {
						failure = errors.New("argument-only generation did not preserve focused and following views")
					}
					found := false
					for row, line := range a.rows {
						if line.Section == "draft-body" && strings.Contains(line.Text, "printf ready") {
							a.chatCursor, a.focus, found = row, "chat", true
							break
						}
					}
					if !found {
						failure = errors.New("inline received text missing before completion")
					}
					a.Update(tea.KeyMsg{Type: tea.KeyEnter})
					inspected = a.inspection
					inspectedReader = a.inputReader()
					if a.inspection == nil {
						failure = errors.New("received request could not be inspected")
					}
				}
				if i == 2 {
					if a.inputReader() != inspectedReader || inspectedReader.Buffer.String() != "printf ready now" || !inspected.Preview.follow {
						failure = errors.New("argument-only delta did not update the same following reader")
					}
					a.Update(key("ggV"))
				}
				if i == 3 && (inspectedReader.Buffer.String() != "printf ready now" || !inspected.Preview.pending) {
					failure = errors.New("stream update changed an active selection")
				}
				if i > 1 && a.inspection != inspected {
					failure = errors.New("later bytes replaced the inspected request")
				}
				if a.statusSnapshot()["activity"] != "preparing request_command" {
					failure = errors.New("live request did not publish its actual preparation activity")
				}
				if !a.busy || a.drafts.status != "" || a.taken() != nil || a.popup != nil || len(a.jobs.Snapshot()) != 0 || len(a.Session.Messages) != 1 {
					failure = errors.New("draft changed execution or history before final response")
				}
				if a.drafts.text != a.partial.Content {
					failure = errors.New("native argument generation changed the received prose projection")
				}
				saved, err := a.Store.Load(a.Session.ID)
				if err != nil || len(saved.Messages) != 1 || saved.Messages[0].Role != "user" {
					failure = errors.New("draft altered persisted history before final response")
				}
				return nil
			})
			if failure != nil {
				return failure
			}
		}
		select {
		case chunks <- `{"choices":[{"finish_reason":"tool_calls"}]}` + "\n\ndata: [DONE]":
		case <-ctx.Done():
			return ctx.Err()
		}
		close(chunks)
		if err := settled(ctx, loop, func() bool {
			return !a.busy && a.drafts.status == "generated" && a.drafts.text == "before\nafter\n" && a.taken() != nil && a.popup == nil && a.held != nil && a.inspection == inspected && a.inspection.Preview.status == "generated" && len(a.jobs.Snapshot()) == 0
		}); err != nil {
			return err
		}
		var selectionFailure error
		loop(func() tea.Cmd {
			status := a.statusSnapshot()
			if status["working"] != false || status["activity"] != "request_command · waiting for approval" {
				selectionFailure = errors.New("generated request retained active preparation status at approval")
			}
			_, cmd := a.Update(key("y"))
			if string(a.Prompt.Register) != "printf ready now\n" || inspectedReader.Buffer.String() != "printf ready now later" || inspected.Preview.pending {
				selectionFailure = errors.New("completion lost the selected snapshot or failed to release the latest source")
			}
			return cmd
		})
		if selectionFailure != nil {
			return selectionFailure
		}
		loop(func() tea.Cmd {
			request = a.taken().Call
			a.key(key(":"))
			a.key(key("q"))
			return a.key(tea.KeyMsg{Type: tea.KeyEnter})
		})
		return settled(ctx, loop, func() bool {
			return a.inspection == nil && a.taken() != nil && a.taken().ID == request.ID && string(a.taken().Arguments) == string(request.Arguments) && a.asking() != nil
		})
	})
	select {
	case <-written:
	case <-time.After(time.Second):
		t.Fatal("native stream writer did not stop")
	}
	a.stopAgent("decline")
	if a.drafts.status != "generated" {
		t.Fatal("later approval rejection relabelled generation")
	}
}

func TestDraftStreamFreezesOnlyMatchingCatalogRecipes(t *testing.T) {
	a := pluginFixture(t, `local function register(pointer)
	wraith.tools.register("drafted", {
		replace = true,
		description = "show a draft",
		parameters = { type = "object" },
		preview = { text = pointer },
		run = function() end,
	})
end
register("/body")
wraith.commands.create("recipe", function()
	register("/replacement")
end)`)
	a.Client = a.providerClient(a.Config)
	draftsCommands(a).startDrafts(nil)
	first := a.drafts
	input := draftSource{name: "drafted", arguments: `{"body":"old selection","replacement":"new selection"}`}
	applyPluginEvents(t, a, a.runCommand("recipe"))
	if a.pluginManifest.Tools[0].Preview.Text != "/replacement" || first.project(input, nil).projection.body != "old selection" {
		t.Fatal("accepted publication changed the in-flight recipe")
	}
	draftsCommands(a).startDrafts(first)
	if a.drafts.project(input, nil).projection.body != "old selection" {
		t.Fatal("repair reinterpreted the request's frozen recipe")
	}
	draftsCommands(a).startDrafts(nil)
	if a.drafts.project(input, nil).projection.body != "new selection" {
		t.Fatal("new request did not capture the accepted recipe")
	}
}

func TestDraftStreamBoundsAndSnapshots(t *testing.T) {
	a := fixture(t)
	draftsCommands(a).startDrafts(nil)
	first := a.takeDrafts(streamMsg{Chunk: ollama.Response{Drafts: []ollama.CallDelta{
		{Index: -1}, {Index: ollama.MaxCalls}, {Index: 0, Name: "same", Arguments: "first"}, {Index: ollama.MaxCalls - 1, Name: "same", Arguments: "last"},
	}}})
	if first == nil || !a.drafts.scheduled || a.takeDrafts(streamMsg{Chunk: ollama.Response{Drafts: []ollama.CallDelta{{Index: 0, Arguments: " more"}}}}) != nil {
		t.Fatal("draft refresh was not coalesced")
	}
	a.update(first())
	before := a.drafts.sources
	if len(before) != 2 || before[0].arguments != "first more" || before[1].index != ollama.MaxCalls-1 || a.drafts.scheduled {
		t.Fatalf("ordinal or refresh ownership lost: %+v", before)
	}
	for _, index := range []int{0, ollama.MaxCalls - 1} {
		call := &a.drafts.calls[index]
		a.takeDrafts(streamMsg{Chunk: ollama.Response{Drafts: []ollama.CallDelta{{Index: index, Name: strings.Repeat("n", 128-call.name.Len()), Arguments: strings.Repeat("x", modeltool.MaxArguments-call.arguments.Len())}}}})
		if call.limited {
			t.Fatal("exact display bound was rejected")
		}
		delta := ollama.CallDelta{Index: index, Name: "overflow"}
		if index != 0 {
			delta.Name, delta.Arguments = "", "overflow"
		}
		a.takeDrafts(streamMsg{Chunk: ollama.Response{Drafts: []ollama.CallDelta{delta, {Index: index, Arguments: "ignored"}}}})
		if !call.limited || call.name.Len() != 128 || call.arguments.Len() != modeltool.MaxArguments {
			t.Fatal("aggregate overflow extended a retained prefix")
		}
	}
	a.refreshDrafts(a.drafts)
	if !a.drafts.sources[0].limited || !a.drafts.sources[1].limited || before[0].arguments != "first more" || before[1].arguments != "last" {
		t.Fatal("overflow flag or retained snapshot changed")
	}
}

func TestDraftStreamRetryCancellationAndReplacement(t *testing.T) {
	a := fixture(t)
	draftsCommands(a).startDrafts(nil)
	old := a.drafts
	a.receive(streamMsg{Chunk: ollama.Response{Message: session.Message{Content: "first"}}})
	a.receive(streamMsg{Retry: 1})
	current := a.drafts
	a.receive(streamMsg{Chunk: ollama.Response{Message: session.Message{Content: "second"}}})
	a.update(draftRefresh{old})
	if old == current || old.attempt == current.attempt || old.status != "rejected" || old.text != "first" || !current.scheduled || current.revision != 0 {
		t.Fatal("old refresh altered the new repair attempt")
	}
	a.stopAgent("user")
	a.receive(streamMsg{Final: true, Chunk: ollama.Response{Message: session.Message{Content: "late success"}}})
	if current.status != "cancelled" || current.text != "second" {
		t.Fatal("late completion extended stopped generation")
	}
	a.queued = []string{"retain me"}
	a.resume(a.Session.ID)
	if a.drafts != current {
		t.Fatal("refused resume discarded draft state")
	}
	a.queued = nil
	if err := a.Store.Save(a.Session); err != nil {
		t.Fatal(err)
	}
	a.resume(a.Session.ID)
	a.update(draftRefresh{current})
	if a.drafts != nil {
		t.Fatal("same-id resume retained transient draft state")
	}
}

func TestDraftStreamRefreshStaysWithItsConversation(t *testing.T) {
	a := fixture(t)
	draftsCommands(a).startDrafts(nil)
	shown := a.drafts
	other := &conversation{Session: session.New("other"), Client: a.Client, streamSerial: 1}
	a.within(other, func() tea.Cmd {
		draftsCommands(a).startDrafts(nil)
		a.partial.Content = "unfinished"
		a.takeDrafts(streamMsg{Chunk: ollama.Response{Message: session.Message{Content: "unfinished"}}})
		return nil
	})
	a.update(draftRefresh{other.drafts})
	if a.drafts != shown || shown.revision != 0 || other.drafts.text != "unfinished" {
		t.Fatal("background refresh changed the shown conversation")
	}
	a.within(other, func() tea.Cmd {
		return a.receive(streamMsg{Serial: 1, Final: true, Err: errors.New("fixture failure"), Chunk: ollama.Response{Message: session.Message{Role: "assistant", Content: "unfinished final text"}}})
	})
	if a.drafts != shown || other.drafts.status != "failed" || other.drafts.text != "unfinished final text" {
		t.Fatal("final response did not flush its own latest text")
	}
}
