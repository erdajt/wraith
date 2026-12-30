package ui

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/erdajt/wraith/internal/config"
)

func TestLuaCleanupNoticeReachesWorkspace(t *testing.T) {
	a := pluginFixture(t, `return function() error("cleanup failed") end`)
	wait := a.watchPluginNotices(a.plugins)
	a.plugins.Close()
	result := make(chan pluginNoticeMsg, 1)
	go func() {
		if message, ok := wait().(pluginNoticeMsg); ok {
			result <- message
		}
	}()

	select {
	case message := <-result:
		a.Update(message)
		if !strings.Contains(a.notice, "cleanup failed") {
			t.Fatalf("cleanup error missing: %q", a.notice)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("cleanup error did not reach the workspace")
	}
}

func TestLuaNoticeLabelsRetiredRuntimeAndStripsControls(t *testing.T) {
	a := pluginFixture(t, "")
	retired := pluginFixture(t, "")
	a.notice = "current"
	if cmd := a.applyPluginNotice(pluginNoticeMsg{Runtime: retired.plugins, Text: "retired"}); cmd == nil || !strings.Contains(a.notice, "previous configuration cleanup") {
		t.Fatal("retired runtime diagnostic lost its origin")
	}

	a.applyPluginNotice(pluginNoticeMsg{Runtime: a.plugins, Text: "cleanup\nfailed\x1b[2J"})
	if strings.ContainsAny(a.notice, "\n\x1b") || !strings.Contains(a.notice, "cleanup failed") {
		t.Fatalf("unsafe or missing diagnostic: %q", a.notice)
	}
}

// TestALuaFailureIsReadable in the one line it has, whether a command or an observer failed.
func TestALuaFailureIsReadable(t *testing.T) {
	a := pluginFixture(t, `wraith.commands.create("fail", function() error("no luck") end)`)
	want := "lua: " + filepath.Base(a.Paths.Config) + "/init.lua:1: no luck"
	runWorkspace(t, a, a.runCommand("fail"), func(ctx context.Context, loop func(func() tea.Cmd)) error {
		return settled(ctx, loop, func() bool { return a.notice == want })
	})
	a.applyPluginNotice(pluginNoticeMsg{Runtime: a.plugins, Text: "event jobs_changed observer config: @/home/some/init.lua:1: no luck\nstack traceback:\n\t[G]: in function 'error'"})
	if a.notice != "lua: event jobs_changed observer config: some/init.lua:1: no luck" {
		t.Fatal(a.notice)
	}
}

// TestTheFileOfALuaFailureIsShort however it is written, and other words stay.
func TestTheFileOfALuaFailureIsShort(t *testing.T) {
	for said, want := range map[string]string{
		"@/home/a user/my pack/init.lua line:2(column:7) near '=': syntax error": "my pack/init.lua:2 near '=': syntax error",
		"module x: /home/user/pack/lua/x.lua:3: see /etc/hosts and notes.lua:4":  "module x: lua/x.lua:3: see /etc/hosts and notes.lua:4",
		"exit status 1: nothing here":                                            "exit status 1: nothing here",
	} {
		if got := scriptFault(said); got != want {
			t.Errorf("%q became %q", said, got)
		}
	}
}

func TestLuaReloadReportsPreviousCleanupFailure(t *testing.T) {
	a := pluginFixture(t, `return function() error("release failed") end`)
	previous := a.plugins
	wait := a.watchPluginNotices(previous)
	if err := config.Save(config.File(a.Paths.Config), a.Config); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(a.Paths.Config, "init.lua"), []byte(`wraith.commands.create("current", function() end)`), 0600); err != nil {
		t.Fatal(err)
	}
	a.Update(a.reloadPlugins()())
	select {
	case <-previous.Done():
	case <-time.After(time.Second):
		t.Fatal("previous runtime did not finish cleanup")
	}
	a.Update(wait())
	if a.plugins == previous || !strings.Contains(a.notice, "previous configuration cleanup") || !strings.Contains(a.notice, "release failed") {
		t.Fatalf("reload lost cleanup failure: %q", a.notice)
	}
}

func TestLuaNoticeWaitEndsWithWorkspace(t *testing.T) {
	a := pluginFixture(t, "")
	wait := a.watchPluginNotices(a.plugins)
	a.Close()
	done := make(chan struct{})
	go func() { wait(); close(done) }()
	select {
	case <-done:
	case <-time.After(time.Second):
		t.Fatal("notice watcher survived workspace shutdown")
	}
}
