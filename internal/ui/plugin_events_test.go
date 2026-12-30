package ui

import (
	"context"
	"fmt"
	"net/http"
	"testing"
	"time"

	tea "github.com/charmbracelet/bubbletea"
)

func TestLuaWindowEventsSeeUpdatedGeometry(t *testing.T) {
	a := pluginFixture(t, `wraith.events.on("window_changed", function() local views = wraith.windows.list(); assert(views[1].visible and views[1].width > 0); wraith.notify(tostring(#views)) end)`)
	a.width, a.height, a.focus = 120, 40, "chat"
	a.key(tea.KeyMsg{Type: tea.KeyCtrlW})
	_, cmd := a.Update(key("v"))
	if cmd == nil {
		t.Fatal("window event was not queued")
	}
	a.Update(cmd())
	if a.notice != "2" {
		t.Fatalf("event saw outdated window geometry: %s", a.notice)
	}
}

func TestLuaCallbackChainsStopWithoutBlockingInput(t *testing.T) {
	a := pluginFixture(t, `wraith.commands.create("repeat", function() wraith.action("command.repeat") end)`)
	cmd := a.runCommand("repeat")
	for i := 0; cmd != nil && i < 20; i++ {
		_, cmd = a.Update(cmd())
	}
	if cmd != nil || a.notice != "plugin callback chain limit reached" {
		t.Fatalf("recursive callback chain did not stop: %s", a.notice)
	}
	a.key(key("draft"))
	if a.Prompt.String() != "draft" {
		t.Fatal("callback chain blocked normal input")
	}
}

// TestAStateIsAnnouncedAfterAChainThatWasTooLong of updates that each found another change, and not for ever when the
// listener makes the change itself.
func TestAStateIsAnnouncedAfterAChainThatWasTooLong(t *testing.T) {
	for name, source := range map[string]string{
		"busy": `seen = 0; wraith.events.on("status_changed", function(ctx) seen = seen + 1; wraith.notify(ctx.status.title) end)`,
		"own":  `seen = 0; wraith.events.on("status_changed", function() seen = seen + 1; wraith.status.set("seen", { text = tostring(seen) }) end)`,
	} {
		t.Run(name, func(t *testing.T) {
			a := pluginFixture(t, source)
			a.width, a.height, a.Session.Title = 100, 30, "title 0"
			_, cmd := a.Update(nil)
			results, waiting := 0, []tea.Cmd{cmd}
			for len(waiting) > 0 && results < 100 {
				next := waiting[0]
				waiting = waiting[1:]
				if next == nil {
					continue
				}
				msg := next()
				if batch, ok := msg.(tea.BatchMsg); ok {
					waiting = append(waiting, batch...)
					continue
				}
				if _, ok := msg.(pluginResultMsg); ok {
					results++
					if name == "busy" && results < 20 {
						a.Session.Title = fmt.Sprintf("title %d", results)
					}
				}
				_, cmd = a.Update(msg)
				waiting = append(waiting, cmd)
			}
			if name == "busy" && (a.notice != "title 19" || results < 20) {
				t.Fatalf("the last state was not told after %d results: %s", results, a.notice)
			}
			if name == "own" && (a.notice != errPluginChain.Error() || results > 40) {
				t.Fatalf("a listener that announces itself went on: %d results, %s", results, a.notice)
			}
		})
	}
}

// applyPluginEvents consumes event effects without dispatching unrelated background work.
func applyPluginEvents(t *testing.T, a *App, cmd tea.Cmd) {
	t.Helper()
	if cmd == nil {
		return
	}
	switch msg := cmd().(type) {
	case tea.BatchMsg:
		for _, child := range msg {
			applyPluginEvents(t, a, child)
		}
	case pluginResultMsg, pluginScheduledMsg:
		_, next := a.Update(msg)
		applyPluginEvents(t, a, next)
	case workMsg:
		if _, replied := msg.Msg.(toolReplyMsg); replied {
			a.Update(msg)
		}
	}
}

func TestLuaShellCompletionDoesNotEmitResponseEvent(t *testing.T) {
	a := pluginFixture(t, `wraith.events.on("response_finished", function() wraith.notify("model response event") end)`)
	runOwn(t, a, "printf local")

	deadline := time.Now().Add(3 * time.Second)
	for {
		jobs := a.jobs.Snapshot()
		if len(jobs) == 1 && !jobs[0].Record.Finished.IsZero() {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("job did not finish")
		}
		time.Sleep(time.Millisecond)
	}
	_, cmd := a.Update(tick(time.Now()))
	applyPluginEvents(t, a, cmd)
	if a.notice == "model response event" {
		t.Fatal("foreground shell completion emitted response_finished")
	}
}

func TestLuaResponseEventsFollowAcceptedFinalChunks(t *testing.T) {
	for _, test := range []struct {
		name    string
		message streamMsg
		want    bool
	}{
		{"completed", streamMsg{Serial: 2, Final: true}, true},
		{"cancelled", streamMsg{Serial: 2, Final: true, Err: context.Canceled}, true},
		{"stale", streamMsg{Serial: 1, Final: true}, false},
		{"partial", streamMsg{Serial: 2}, false},
		{"repair", streamMsg{Serial: 2, Retry: 1}, false},
	} {
		t.Run(test.name, func(t *testing.T) {
			a := pluginFixture(t, `wraith.events.on("response_finished", function() wraith.notify("model response event") end)`)
			a.streamSerial, a.busy = 2, true
			a.events <- nil
			_, cmd := a.Update(test.message)
			applyPluginEvents(t, a, cmd)
			if got := a.notice == "model response event"; got != test.want {
				t.Fatalf("response event = %v, want %v", got, test.want)
			}
		})
	}
}

func TestLuaResponseEventSurvivesImmediateToolContinuation(t *testing.T) {
	a := pluginFixture(t, `wraith.events.on("response_finished", function() wraith.notify("model response event") end)`+"\n"+inlineTools)
	a.Config.Thinking = "off"
	a.Client.HTTP.Transport = transport(func(r *http.Request) (*http.Response, error) {
		<-r.Context().Done()
		return nil, r.Context().Err()
	})
	a.streamSerial, a.busy, a.agentStopped = 2, true, false
	request := "```wraith-tool\n{\"tool\":\"extension\",\"name\":\"lookup\",\"arguments\":{\"key\":\"alpha\"}}\n```"
	_, cmd := a.Update(streamMsg{Serial: 2, Final: true, Chunk: said(request)})
	if a.busy || a.made() == nil || a.streamSerial != 2 {
		t.Fatalf("the tool call did not leave the conversation free: %s", a.notice)
	}
	runWorkspace(t, a, cmd, func(ctx context.Context, loop func(func() tea.Cmd)) error {
		return settled(ctx, loop, func() bool { return a.busy && a.streamSerial == 3 && a.notice == "model response event" })
	})
}
