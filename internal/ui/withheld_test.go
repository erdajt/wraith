package ui

import (
	"context"
	"errors"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/erdajt/wraith/internal/config"
	"github.com/erdajt/wraith/internal/ollama"
	"github.com/erdajt/wraith/internal/plugin"
	"github.com/erdajt/wraith/internal/session"
)

// brokenStart is an application whose init.lua could not be loaded, and the number of requests it made to a model.
func brokenStart(t *testing.T) (*App, *int) {
	t.Helper()
	root := t.TempDir()
	c := config.Default()
	var none *plugin.Runtime
	a, err := New(c, config.Paths{Config: root + "/config", Data: root + "/data", Cache: root + "/cache"}, session.New("test-model"), false, none)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(a.Close)
	a.PluginError(errors.New("line 3: unexpected symbol\nstack traceback"))
	requests := new(int)
	a.Client.HTTP.Transport = transport(func(*http.Request) (*http.Response, error) {
		*requests++
		return nil, errors.New("reached")
	})
	return a, requests
}

// TestNothingIsSentWithoutTheConfiguration keeps the draft and says why, whatever would have sent something, and
// loading a model does not hide the reason.
func TestNothingIsSentWithoutTheConfiguration(t *testing.T) {
	a, requests := brokenStart(t)
	says := func(what string) {
		t.Helper()
		if *requests != 0 || a.busy || !strings.Contains(a.notice, ":bare · line 3: unexpected symbol") || strings.Contains(a.notice, "traceback") {
			t.Fatalf("%s: %d requests, busy %t · %q", what, *requests, a.busy, a.notice)
		}
	}
	says("start")

	for _, probed := range []error{nil, errors.New("no server")} {
		a.notice, a.loading = "", true
		a.Update(infoMsg{Serial: a.loadSerial, Model: a.Session.Model, Err: probed})
		says("model loaded")
		if probed != nil && !strings.Contains(a.notice, "no server") {
			t.Fatalf("the failed connection is not told: %q", a.notice)
		}
	}

	a.notice, a.loading = "", true
	a.Prompt.Set("hello")
	a.submit()
	says("prompt while the model loads")
	a.notice, a.loading = "", false
	a.submit()
	says("prompt")
	if a.Prompt.String() != "hello" || len(a.Session.Messages) != 0 || a.working() {
		t.Fatalf("draft %q, %d messages", a.Prompt.String(), len(a.Session.Messages))
	}

	for range 4 {
		a.Session.Messages = append(a.Session.Messages, session.Message{Role: "user", Content: "look"}, session.Message{Role: "assistant", Content: "half", Interrupted: true})
	}
	for _, command := range []string{"compact", "retry"} {
		a.notice = ""
		a.runCommand(command)
		says(command)
	}
	if len(a.Session.Messages) != 8 {
		t.Fatal("the interrupted answer was given up")
	}
	a.startTitle()
	if a.titling != "" {
		t.Fatal("a title was asked for")
	}
	if _, err := a.Client.Chat(context.Background(), ollama.Request{Model: "test-model", Messages: []session.Message{{Role: "user", Content: "look"}}}, nil); err == nil || !strings.Contains(err.Error(), "line 3") {
		t.Fatalf("the client sends: %v", err)
	}
	says("client")

	a.runCommand("bare")
	a.popup.Index = 1
	a.finishPluginReload(a.key(tea.KeyMsg{Type: tea.KeyEnter})().(pluginReloadMsg))
	if a.withheld() != "" || a.Prompt.String() != "hello" {
		t.Fatalf("still withheld without packages: %q", a.notice)
	}
}

// TestAStartWithoutItsPackagesSendsNothing holds a configuration that ran without its package manager.
func TestAStartWithoutItsPackagesSendsNothing(t *testing.T) {
	root := t.TempDir()
	paths := config.Paths{Config: root + "/config", Data: root + "/data", Cache: root + "/cache"}
	runtime, err := plugin.OpenWithOptions(t.Context(), root, config.Default(), PluginActions(), plugin.Options{Paths: paths, Defaults: []string{"manager"}})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(runtime.Close)
	a, err := New(config.Default(), paths, session.New("test-model"), false, runtime)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(a.Close)
	if !strings.Contains(a.withheld(), "module manager not found") || !strings.Contains(a.notice, a.withheld()) {
		t.Fatalf("withheld: %q · %q", a.withheld(), a.notice)
	}
}

// TestARefusedReloadKeepsTheReason goes on saying what is broken after a reload that came at the wrong moment, and says
// the new reason after one that brought no packages either.
func TestARefusedReloadKeepsTheReason(t *testing.T) {
	a, _ := brokenStart(t)
	candidate := func() pluginReloadMsg {
		t.Helper()
		runtime, err := plugin.OpenWithOptions(t.Context(), a.Paths.Config, a.Config, PluginActions(), plugin.Options{Paths: a.Paths, Defaults: []string{"manager"}})
		if err != nil {
			t.Fatal(err)
		}
		a.pluginSerial++
		return pluginReloadMsg{Serial: a.pluginSerial, Owner: a.keyOwner(), Draft: a.Prompt.String(), Digest: configDigest(a.Config), Runtime: runtime}
	}

	a.busy = true
	a.finishPluginReload(candidate())
	if a.busy = false; a.plugins != nil || !strings.Contains(a.notice, "finish the current operation") || !strings.Contains(a.withheld(), "unexpected symbol") {
		t.Fatalf("withheld %q · %q", a.withheld(), a.notice)
	}

	a.finishPluginReload(candidate())
	if a.plugins == nil || !strings.Contains(a.withheld(), "module manager not found") || !strings.Contains(a.notice, a.withheld()) {
		t.Fatalf("withheld %q · %q", a.withheld(), a.notice)
	}
}

// TestADemoIsNotHeld says nothing of packages where nothing is sent anyway.
func TestADemoIsNotHeld(t *testing.T) {
	root := t.TempDir()
	var none *plugin.Runtime
	a, err := New(config.Default(), config.Paths{Config: root + "/config", Data: root + "/data", Cache: root + "/cache"}, session.New("test-model"), true, none)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(a.Close)
	if a.withheld() != "" || !strings.HasPrefix(a.notice, "demo workspace") {
		t.Fatalf("withheld %q · %q", a.withheld(), a.notice)
	}
}

// TestAConversationBesideTheScreenWaitsWhileNothingIsSent does not end for it, and goes on afterwards.
func TestAConversationBesideTheScreenWaitsWhileNothingIsSent(t *testing.T) {
	a, sent := coreApp(t, func(string) string { return "found it" })
	a.withhold("a package is missing")
	c, _, err := a.startConversation(conversationSpec{Prompt: "look for it"}, nil)
	if err != nil {
		t.Fatal(err)
	}
	for range 3 {
		a.Update(tick{})
	}
	if len(*sent) != 0 || c.ended || c.ending != "" || len(c.queued) != 1 {
		t.Fatalf("%d requests, ended %t %q, %d queued", len(*sent), c.ended, c.ending, len(c.queued))
	}
	a.withhold("")
	pump(t, a, "the conversation to end", func() bool { return len(a.background) == 0 })
	if last := c.Session.Messages[len(c.Session.Messages)-1]; last.Content != "found it" {
		t.Fatalf("%+v", last)
	}
}

// TestWhatATurnIsOwedWaitsWhileNothingIsSent keeps a shared result for the assistant until it can be sent.
func TestWhatATurnIsOwedWaitsWhileNothingIsSent(t *testing.T) {
	a, sent := coreApp(t, func(string) string { return "noted" })
	a.Session.Messages = []session.Message{{Role: "user", Content: "look"}}
	a.withhold("a package is missing")
	a.continueShared()
	a.Update(tick{})
	a.modelWait = a.Session.ID + "/" + a.generation
	a.resumeAfterLoad(true)
	if len(*sent) != 0 || a.busy || !a.owed() || a.agentStopped {
		t.Fatalf("%d requests, owed %t, stopped %t", len(*sent), a.owed(), a.agentStopped)
	}
	a.withhold("")
	pump(t, a, "the answer", func() bool { return len(a.Session.Messages) == 2 })
}

// holdsAtSend begins to send nothing when the next request of a conversation is about to go out.
func holdsAtSend(a *App, c *conversation) {
	var once sync.Once
	c.Client.Withheld = func() string {
		once.Do(func() { a.withhold("a package is missing") })
		return a.withheld()
	}
}

// TestACallWaitsWhileNothingIsSent asks no gate and starts nothing for a call of any kind, also when its gate answers
// meanwhile, and goes on once afterwards.
func TestACallWaitsWhileNothingIsSent(t *testing.T) {
	for name := range gatedCalls {
		for _, asking := range []bool{false, true} {
			var w waits
			a, _ := gatedApp(t)
			a.gates = []gate{w.gate()}
			if !asking {
				a.withhold("a package is missing")
			}
			_, id := makes(a, name, gatedCalls[name])
			a.withhold("a package is missing")
			if asking {
				w.settle(decision{Verdict: "allow"}, nil)
			}
			for range 3 {
				a.Update(tick{})
			}
			if a.taken() == nil || a.made() != nil || w.asked != map[bool]int{true: 1}[asking] || len(a.jobs.Snapshot()) != 0 || len(answersTo(a.Session, id)) != 0 {
				t.Fatalf("%s, asking %t: asked %d, %d jobs · %q", name, asking, w.asked, len(a.jobs.Snapshot()), a.notice)
			}

			a.withhold("")
			cmd := a.runCall()
			if !asking {
				cmd = w.settle(decision{Verdict: "allow"}, nil)
			}
			runWorkspace(t, a, cmd, func(ctx context.Context, loop func(func() tea.Cmd)) error {
				return settled(ctx, loop, func() bool { return !a.busy && len(answersTo(a.Session, id)) == 1 })
			})
			if told := answersTo(a.Session, id)[0]; w.asked != 1 || told.Evidence == nil || told.Evidence.Error != "" {
				t.Fatalf("%s, asking %t: asked %d, told %+v", name, asking, w.asked, told)
			}
		}
	}
}

// TestARequestThatIsNotSentIsOwed ends neither the turn nor an agent when nothing may be sent any more by the time
// their request goes out, and keeps what is queued.
func TestARequestThatIsNotSentIsOwed(t *testing.T) {
	for _, beside := range []bool{false, true} {
		a, sent := coreApp(t, func(string) string { return "found it" })
		c := a.conversation
		if beside {
			a.withhold("not yet")
			started, _, err := a.startConversation(conversationSpec{Prompt: "look for it"}, nil)
			if err != nil {
				t.Fatal(err)
			}
			c = started
			holdsAtSend(a, c)
			a.withhold("")
		} else {
			holdsAtSend(a, c)
			a.Prompt.Set("look for it")
			a.submit()
		}
		pump(t, a, "the refusal", func() bool { return a.withheld() != "" && !c.busy })
		if !strings.Contains(c.notice, "a package is missing") {
			t.Fatalf("beside %t: nobody is told: %q", beside, c.notice)
		}
		c.queued = append(c.queued, "and then this")
		for range 3 {
			a.Update(tick{})
		}
		if len(*sent) != 0 || c.ended || c.agentStopped || !c.owed() || len(c.queued) != 1 || slices.ContainsFunc(c.Session.Messages, func(m session.Message) bool { return m.Interrupted }) {
			t.Fatalf("beside %t: %d requests, ended %t, owed %t, queued %q: %+v", beside, len(*sent), c.ended, c.owed(), c.queued, c.Session.Messages)
		}

		a.withhold("")
		pump(t, a, "the answer", func() bool { return !c.busy && c.Session.Messages[len(c.Session.Messages)-1].Content == "found it" })
		if len(*sent) != 1 || !strings.Contains((*sent)[0], "look for it") || !strings.Contains((*sent)[0], "and then this") {
			t.Fatalf("beside %t: sent %q", beside, *sent)
		}
	}
}

// TestACompactionThatIsNotSentGivesNothingUp keeps the call that waits for its room.
func TestACompactionThatIsNotSentGivesNothingUp(t *testing.T) {
	a, _ := gatedApp(t)
	a.gates = nil
	for range 12 {
		a.Session.Messages = append(a.Session.Messages, session.Message{Role: "user", Content: "look"}, session.Message{Role: "assistant", Content: "seen"})
	}
	holdsAtSend(a, a.conversation)
	a.queued = []string{"and then this"}
	a.calls = []*pendingCall{{Call: session.Call{ID: "call_1", Name: "lookup", Arguments: []byte(gatedCalls["lookup"])}, taken: true}}
	a.pendingAgent = true
	cmd := a.startCompact()
	if !a.compacting {
		t.Fatalf("no compaction: %q", a.notice)
	}
	runWorkspace(t, a, cmd, func(ctx context.Context, loop func(func() tea.Cmd)) error {
		return settled(ctx, loop, func() bool { return !a.compacting })
	})
	if a.taken() == nil || a.agentStopped || !a.owed() || a.paused() || len(a.queued) != 1 || !strings.Contains(a.notice, "a package is missing") {
		t.Fatalf("taken %v, stopped %t, owed %t, queued %q · %q", a.taken(), a.agentStopped, a.owed(), a.queued, a.notice)
	}
}

// TestSendingFollowsTheRequiredPackages stops and goes on with the package that is missing, and says so each time.
func TestSendingFollowsTheRequiredPackages(t *testing.T) {
	a := pluginFixture(t, `
package.preload.gate = function() return { setup = function() end } end
wraith.plugins.required({ { name = "approval", plugin = "gate", installing = true } })
wraith.commands.create("arrive", function() wraith.plugins.load("gate") end)
wraith.commands.create("leave", function()
 wraith.plugins.unload("gate")
 wraith.plugins.required({ { name = "approval", plugin = "gate" } })
end)
wraith.commands.create("other", function() wraith.commands.create("another", function() end) end)`)
	a.withhold(a.pluginManifest.Unready)
	sent := modelCalls(a, func(string) string { return "noted" })
	try := func(notice string) {
		t.Helper()
		a.Prompt.Set("hello")
		a.submit()
		if len(sent) != 0 || a.Prompt.String() != "hello" || !strings.HasPrefix(a.notice, notice) {
			t.Fatalf("%d requests, draft %q · %q", len(sent), a.Prompt.String(), a.notice)
		}
	}

	try("nothing is sent yet · approval is still being installed")
	a.PluginError(errors.New("line 3"))
	try("nothing is sent yet · approval is still being installed")
	applyPluginEvents(t, a, a.runCommand("arrive"))
	if a.withheld() != "" || a.notice != "the packages are loaded · messages are sent again" {
		t.Fatalf("withheld %q · %q", a.withheld(), a.notice)
	}
	a.notice = ""
	applyPluginEvents(t, a, a.runCommand("other"))
	if a.withheld() != "" || a.notice != "" {
		t.Fatalf("withheld %q · %q", a.withheld(), a.notice)
	}
	applyPluginEvents(t, a, a.runCommand("leave"))
	if !strings.Contains(a.notice, "approval is not loaded") {
		t.Fatalf("nobody is told: %q", a.notice)
	}
	try("nothing is sent until :reload or :bare · approval is not loaded")
	applyPluginEvents(t, a, a.runCommand("arrive"))
	a.submit()
	drain(t, a)
	if len(sent) != 1 {
		t.Fatalf("%d requests · %q", len(sent), a.notice)
	}
}

// TestAReloadMayWaitForAPackage takes a configuration whose package is still being installed, and none whose package is
// broken.
func TestAReloadMayWaitForAPackage(t *testing.T) {
	for source, taken := range map[string]bool{`{ name = "approval", installing = true }`: true, `{ name = "approval", problem = "no disk" }`: false} {
		a := pluginFixture(t, `wraith.plugins.required({})`)
		running := a.plugins
		if err := os.WriteFile(filepath.Join(a.Paths.Config, "init.lua"), []byte(`wraith.plugins.required({ `+source+` })`), 0600); err != nil {
			t.Fatal(err)
		}
		runtime, err := plugin.OpenWithOptions(t.Context(), a.Paths.Config, a.Config, PluginActions(), plugin.Options{Paths: a.Paths})
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(runtime.Close)
		a.pluginSerial++
		a.finishPluginReload(pluginReloadMsg{Serial: a.pluginSerial, Owner: a.keyOwner(), Draft: a.Prompt.String(), Digest: configDigest(a.Config), Runtime: runtime})
		if (a.plugins == runtime) != taken || (a.plugins == running) == taken || (a.withheld() != "") != taken || !strings.Contains(a.notice, "approval") {
			t.Fatalf("%s: taken %t, withheld %q · %q", source, a.plugins == runtime, a.withheld(), a.notice)
		}
	}
}
