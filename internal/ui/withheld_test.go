package ui

import (
	"context"
	"errors"
	"net/http"
	"strings"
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

// TestAStartWithoutItsPackagesSendsNothing holds a configuration that ran and left the package manager out.
func TestAStartWithoutItsPackagesSendsNothing(t *testing.T) {
	root := t.TempDir()
	paths := config.Paths{Config: root + "/config", Data: root + "/data", Cache: root + "/cache"}
	runtime, err := plugin.OpenWithOptions(t.Context(), root, config.Default(), PluginActions(), plugin.Options{Paths: paths, Manager: "manager"})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(runtime.Close)
	a, err := New(config.Default(), paths, session.New("test-model"), false, runtime)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(a.Close)
	if !strings.Contains(a.withheld(), "without calling its setup") || !strings.Contains(a.notice, a.withheld()) {
		t.Fatalf("withheld: %q · %q", a.withheld(), a.notice)
	}
}

// TestARefusedReloadKeepsTheReason goes on saying what is broken after a reload that came at the wrong moment, and says
// the new reason after one that brought no packages either.
func TestARefusedReloadKeepsTheReason(t *testing.T) {
	a, _ := brokenStart(t)
	candidate := func() pluginReloadMsg {
		t.Helper()
		runtime, err := plugin.OpenWithOptions(t.Context(), a.Paths.Config, a.Config, PluginActions(), plugin.Options{Paths: a.Paths, Manager: "manager"})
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
	if a.plugins == nil || !strings.Contains(a.withheld(), "without calling its setup") || !strings.Contains(a.notice, a.withheld()) {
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
