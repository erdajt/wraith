package ui

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"strings"
	"testing"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/erdajt/wraith/internal/config"
	"github.com/erdajt/wraith/internal/plugin"
	"github.com/erdajt/wraith/internal/session"
)

func TestLuaAbandonedHostActionsDiscardReservedFilesystemWork(t *testing.T) {
	for _, failure := range []string{"blocked prompt", "failed editor"} {
		t.Run(failure, func(t *testing.T) {
			path := filepath.Join(t.TempDir(), "unaccepted")
			action := `wraith.prompt.set("blocked")`
			if failure == "failed editor" {
				action = `wraith.action("editor.open")`
			}
			a := pluginFixture(t, fmt.Sprintf(`local reserved
wraith.commands.create("start", function()
 %s
 reserved = wraith.fs.write_async(%q, "unaccepted", function() error("must not run") end)
end)
wraith.commands.create("check", function()
 assert(not pcall(wraith.resource.status, reserved))
 wraith.notify("released")
end)`, action, path))
			result := a.runCommand("start")().(pluginResultMsg)
			if failure == "blocked prompt" {
				a.popup = &menu{Kind: "approval"}
				a.applyPluginResult(result)
				a.popup = nil
			} else {
				a.applyPluginResult(result)
				if !a.editing || a.editorFile == nil {
					t.Fatal("editor did not hold the remaining resource effect")
				}
				a.Update(editedMsg{Kind: "prompt", File: a.editorFile, Err: errors.New("editor failed")})
			}
			a.Update(a.runCommand("check")())
			if a.notice != "released" {
				t.Fatalf("abandoned resource remained reserved: %s", a.notice)
			}
			if _, err := os.Stat(path); !os.IsNotExist(err) {
				t.Fatalf("unaccepted filesystem operation ran: %v", err)
			}
		})
	}
}

func TestLuaRejectedStartupCannotActivateFilesystemWork(t *testing.T) {
	a := fixture(t)
	path := filepath.Join(t.TempDir(), "unaccepted")
	source := fmt.Sprintf(`wraith.fs.write_async(%q, "unaccepted", function() end)
wraith.config.set("keys.editor", "<C-s>")`, path)
	if err := os.WriteFile(filepath.Join(a.Paths.Config, "init.lua"), []byte(source), 0600); err != nil {
		t.Fatal(err)
	}
	runtime, err := LoadPlugin(t.Context(), a.Paths.Config, a.Config, a.Paths)
	if runtime != nil {
		runtime.Close()
		t.Fatal("invalid host mapping was installed")
	}
	if err == nil || !strings.Contains(err.Error(), "conflicting default key") {
		t.Fatalf("candidate did not fail host validation: %v", err)
	}
	if _, err := os.Stat(path); !os.IsNotExist(err) {
		t.Fatalf("rejected startup performed external work: %v", err)
	}
}

func TestLuaServiceCanReleaseItselfAfterItsFinalUpdate(t *testing.T) {
	a := pluginFixture(t, `wraith.timer.start(1, function(ctx)
 wraith.prompt.set("finished")
 wraith.resource.release(ctx.resource.id)
 wraith.notify("complete")
end)`)
	result := resourceResult(t, a)
	a.applyPluginResult(result.Result)
	if a.Prompt.String() != "finished" || a.notice != "complete" || a.plugins.ResourceValid(*result.Result.Resource) {
		t.Fatal("self release lost earlier effects or retained the completed handle")
	}
}

// TestAFirstStartHasItsPackages where not even the folder of the configuration is there, and writes the first one only once.
func TestAFirstStartHasItsPackages(t *testing.T) {
	root := t.TempDir()
	paths := config.Paths{Config: root + "/config", Data: root + "/data", Cache: root + "/cache"}
	load := func() plugin.Manifest {
		t.Helper()
		r, err := LoadPlugin(t.Context(), paths.Config, config.Default(), paths)
		if err != nil {
			t.Fatal(err)
		}
		defer r.Close()
		return r.Manifest()
	}
	if m := load(); strings.Contains(m.Unready, "wraith.manager") || len(m.Diagnostics) != 0 {
		t.Fatalf("%q %q", m.Unready, m.Diagnostics)
	}

	mine := "-- mine\nreturn {}\n"
	for _, name := range []string{"init.lua", "lua/plugins/init.lua", "lua/plugins/colorschemes.lua"} {
		if err := os.WriteFile(filepath.Join(paths.Config, name), []byte(mine), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	if m := load(); len(m.Diagnostics) != 0 {
		t.Fatalf("the next start: %q", m.Diagnostics)
	}
	for _, name := range []string{"init.lua", "lua/plugins/init.lua", "lua/plugins/colorschemes.lua"} {
		if data, err := os.ReadFile(filepath.Join(paths.Config, name)); err != nil || string(data) != mine {
			t.Fatalf("%s was written again: %v\n%s", name, err, data)
		}
	}
}

// TestAConfigurationThatCannotBeWrittenIsSaid while wraith goes on with what it brings.
func TestAConfigurationThatCannotBeWrittenIsSaid(t *testing.T) {
	a := fixture(t)
	if err := os.WriteFile(filepath.Join(a.Paths.Config, "lua"), nil, 0o600); err != nil {
		t.Fatal(err)
	}
	r, err := LoadPlugin(t.Context(), a.Paths.Config, a.Config, a.Paths)
	if err != nil {
		t.Fatal(err)
	}
	defer r.Close()
	if m := r.Manifest(); strings.Contains(m.Unready, "wraith.manager") || len(m.Diagnostics) != 1 || !strings.HasPrefix(m.Diagnostics[0], "the first init.lua could not be written: ") {
		t.Fatalf("%q %q", m.Unready, m.Diagnostics)
	}
}

// TestAReloadWritesNoConfiguration for somebody who took theirs away while wraith runs.
func TestAReloadWritesNoConfiguration(t *testing.T) {
	a := fixture(t)
	offline(t, a)
	ready := shipped(t, a, only("none"))
	runWorkspace(t, a, ready, func(ctx context.Context, loop func(func() tea.Cmd)) error {
		if err := settled(ctx, loop, func() bool { return !a.pluginManifest.Starting && !a.loading }); err != nil {
			return err
		}
		if err := os.Remove(filepath.Join(a.Paths.Config, "init.lua")); err != nil {
			return err
		}
		var before *plugin.Runtime
		loop(func() tea.Cmd {
			before = a.plugins
			return a.runCommand("/reload")
		})
		if err := settled(ctx, loop, func() bool { return a.plugins != before }); err != nil {
			return fmt.Errorf("%w: %s", err, a.notice)
		}
		return nil
	})
	if found, err := filepath.Glob(filepath.Join(a.Paths.Config, "*lua*")); err != nil || len(found) != 0 {
		t.Fatalf("the reload wrote %v: %v", found, err)
	}
}

// TestAConfigurationWithoutItsPackagesSaysSo looks at the manager itself, however init.lua came to leave it out, and
// a reload keeps the running packages then.
func TestAConfigurationWithoutItsPackagesSaysSo(t *testing.T) {
	a := fixture(t)
	load := func(source string) *plugin.Runtime {
		t.Helper()
		if err := os.WriteFile(filepath.Join(a.Paths.Config, "init.lua"), []byte(source), 0600); err != nil {
			t.Fatal(err)
		}
		runtime, err := LoadPlugin(t.Context(), a.Paths.Config, a.Config, a.Paths)
		if err != nil {
			t.Fatal(err)
		}
		return runtime
	}
	reload := func(runtime *plugin.Runtime) {
		a.loading = false
		a.pluginSerial++
		a.finishPluginReload(pluginReloadMsg{Runtime: runtime, Serial: a.pluginSerial, Owner: a.keyOwner(), Draft: a.Prompt.String(), Digest: configDigest(a.Config)})
	}

	broken := map[string]string{
		`require("shroud")`: "the package manager was not set up",
		`pcall(require("shroud").setup, { "not a package/" })`:                              "the package manager was not set up",
		`require("shroud").setup = function() end; require("shroud").setup()`:               "the package manager was not set up",
		`package.preload["wraith.manager.spec_official"] = function() error("no disk") end`: "no disk",
	}
	for source, want := range broken {
		runtime := load(source)
		if got := runtime.Manifest().Unready; !strings.Contains(got, want) {
			t.Fatalf("%s: %q", source, got)
		}
		runtime.Close()
	}

	reload(load(`require("shroud")`))
	if a.plugins == nil || a.pluginManifest.Unready == "" {
		t.Fatalf("nothing was running, and the newest configuration was refused: %q", a.notice)
	}
	for _, source := range []string{"", `require("shroud").setup({})`} {
		reload(load(source))
		if a.pluginManifest.Unready != "" {
			t.Fatalf("%q: %s", source, a.pluginManifest.Unready)
		}
	}
	running := a.plugins
	reload(load(`require("shroud")`))
	if a.plugins != running || !strings.Contains(a.notice, "the package manager was not set up") {
		t.Fatalf("the running packages were replaced: %q", a.notice)
	}
}

// TestBareGoesOnWithoutPackages asks first, takes everything of init.lua away without running it, keeps the model of
// the conversation, and gives it all back with a reload.
func TestBareGoesOnWithoutPackages(t *testing.T) {
	a := pluginFixture(t, echoExtension+`wraith.commands.create("mine", function() end)`)
	if err := os.WriteFile(filepath.Join(a.Paths.Config, "init.lua"), []byte(`error("broken since")`), 0600); err != nil {
		t.Fatal(err)
	}
	finish := func(cmd tea.Cmd) {
		t.Helper()
		if cmd == nil {
			t.Fatal(a.notice)
		}
		a.finishPluginReload(cmd().(pluginReloadMsg))
	}
	offered := func() bool {
		_, command := a.pluginManifest.LookupCommand("mine")
		_, tool := a.packageTool("inspect")
		return command && tool
	}

	a.Session.Provider = a.Config.Provider
	running := a.plugins
	a.runCommand("bare")
	if a.popup == nil || a.popup.Kind != "bare" {
		t.Fatalf("nobody was asked: %q", a.notice)
	}
	if cmd := a.key(tea.KeyMsg{Type: tea.KeyEnter}); cmd != nil || a.popup != nil || a.plugins != running || !offered() {
		t.Fatalf("the first answer keeps everything: %q", a.notice)
	}

	a.Prompt.Set("hello")
	a.runCommand("bare")
	a.popup.Index = 1
	finish(a.key(tea.KeyMsg{Type: tea.KeyEnter}))
	if offered() || a.pluginManifest.Unready != "" || a.Session.Model != "test-model" || a.loading || a.Prompt.String() != "hello" {
		t.Fatalf("%q, model %s, draft %q", a.notice, a.Session.Model, a.Prompt.String())
	}
	modelCalls(a, func(string) string { return "hello yourself" })
	a.submit()
	drain(t, a)
	if last := a.Session.Messages[len(a.Session.Messages)-1]; last.Content != "hello yourself" {
		t.Fatalf("%+v · %q", last, a.notice)
	}

	finish(a.reloadPlugins())
	if !strings.Contains(a.notice, "broken since") || offered() {
		t.Fatalf("a broken file replaced the bare configuration: %q", a.notice)
	}
}

// TestBareSaysWhereTheConversationGoesOn names the provider and model it moves to, where yaml does not know its own.
func TestBareSaysWhereTheConversationGoesOn(t *testing.T) {
	a := pluginFixture(t, "")
	a.runCommand("bare")
	if !strings.HasPrefix(a.popup.About, "without packages private values") || strings.Contains(a.popup.About, " · ") {
		t.Fatalf("yaml knows the provider: %q", a.popup.About)
	}
	a.popup = nil
	yaml := config.Default()
	a.Config.Providers = maps.Clone(a.Config.Providers)
	a.Config.Providers["mine"], a.Config.Provider = config.Provider{Kind: "openai"}, "mine"
	a.runCommand("bare")
	if want := " · config.yaml does not know mine: this conversation goes on with " + yaml.Provider + " · " + yaml.Model; a.popup == nil || !strings.HasSuffix(a.popup.About, want) {
		t.Fatalf("got %q · %q", a.popup.About, a.notice)
	}
	open := a.popup
	a.runCommand("bare")
	if a.popup != open {
		t.Fatal("a second question took the place of the first")
	}
	open.Index = 1
	a.finishPluginReload(a.key(tea.KeyMsg{Type: tea.KeyEnter})().(pluginReloadMsg))
	if a.Session.Provider != yaml.Provider || a.Session.Model != yaml.Model {
		t.Fatalf("the conversation is on %s · %s: %q", a.Session.Provider, a.Session.Model, a.notice)
	}
}

// TestBareSaysThatAProviderNeedsInitLua says so where yaml names a provider that only init.lua can serve.
func TestBareSaysThatAProviderNeedsInitLua(t *testing.T) {
	a := pluginFixture(t, "")
	a.Config.Provider = "mine"
	if err := os.WriteFile(filepath.Join(a.Paths.Config, "config.yaml"), []byte("providers:\n  mine:\n    kind: plugin\n"), 0600); err != nil {
		t.Fatal(err)
	}
	a.runCommand("bare")
	if a.popup == nil || !strings.HasPrefix(a.popup.About, "without packages private values are neither hidden nor filled in") || !strings.HasSuffix(a.popup.About, " · mine is a provider of init.lua: it is unavailable until /reload") {
		t.Fatalf("got %+v · %q", a.popup, a.notice)
	}
}

// TestBareWaitsForAReplyAndForNoModel asks at once in both cases, and loads the model again afterwards.
func TestBareWaitsForAReplyAndForNoModel(t *testing.T) {
	a := pluginFixture(t, "")
	a.Session.Provider = a.Config.Provider
	choose := func() tea.Cmd {
		t.Helper()
		a.runCommand("bare")
		if a.popup == nil {
			t.Fatalf("nobody was asked: %q", a.notice)
		}
		a.popup.Index = 1
		return a.key(tea.KeyMsg{Type: tea.KeyEnter})
	}

	running := a.plugins
	a.busy = true
	if cmd := choose(); cmd != nil || len(a.deferred) != 1 {
		t.Fatalf("it did not wait for the reply: %q", a.notice)
	}
	a.busy, a.deferred = false, nil

	a.probe()
	a.Session.Messages = []session.Message{{Role: "user", Content: "look"}}
	a.generation, a.agentStopped = session.ID(), false
	a.modelWait = a.Session.ID + "/" + a.generation
	overtaken := a.loadSerial
	first, second := choose(), choose()
	if first == nil || second == nil {
		t.Fatalf("it waits for a model: %q", a.notice)
	}
	a.owe()
	a.Update(tick{})
	if a.busy {
		t.Fatal("the turn that waits for the model went on without it")
	}
	a.Update(first())
	if a.plugins != running || a.loadSerial != overtaken {
		t.Fatalf("the choice that was made again took effect: %q", a.notice)
	}
	a.Update(second())
	a.Update(infoMsg{Serial: overtaken, Model: a.Session.Model, Err: context.Canceled})
	if a.plugins == running || !a.loading || a.loadSerial <= overtaken || strings.Contains(a.notice, "canceled") {
		t.Fatalf("replaced %t, loading %t · %q", a.plugins != running, a.loading, a.notice)
	}

	running, overtaken = a.plugins, a.loadSerial
	cmd := choose()
	a.busy = true
	a.Update(cmd())
	if a.plugins != running || !a.loading || a.loadSerial != overtaken {
		t.Fatalf("a refused replacement ended the load: %q", a.notice)
	}
}
