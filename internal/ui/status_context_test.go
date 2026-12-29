package ui

import (
	"context"
	"reflect"
	"strings"
	"testing"
	"unicode/utf8"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/x/ansi"
	"github.com/erdajt/wraith/internal/session"
	"github.com/erdajt/wraith/internal/terminal"
	"github.com/erdajt/wraith/internal/variables"
)

func TestLatestUserStatusTracksExactSourceThroughLua(t *testing.T) {
	a := pluginFixture(t, `wraith.events.on("status_changed", function(ctx)
	assert(wraith.capabilities.latest_user)
	local latest = ctx.status.latest_user
	wraith.notify((ctx.status.working and "working:" or "") .. (latest and latest.id or "none"))
	if latest then
		latest.id, latest.text = "changed", "changed"
	end
end)`)
	told(t, a)
	if a.notice != "none" {
		t.Fatal("missing user message was not nil in Lua")
	}
	a.Session.Messages = []session.Message{
		{Role: "user", Content: strings.Repeat("界", 400) + "a"},
		{Role: "assistant", Content: "response"},
		{Role: "user", Content: "legacy receipt", Evidence: &session.Evidence{Kind: "result"}},
		{Role: "notice", Content: "new receipt"},
	}
	a.queued = []string{"unsent next prompt"}
	told(t, a)
	before := a.latestUserStatus()
	text := before["text"].(string)
	if a.notice != workspaceMessageID(a.Session, 0) || before["id"] != a.notice || len(text) > 1024 || !utf8.ValidString(text) || before["truncated"] != true {
		t.Fatalf("wrong source, bounds or mutable Lua snapshot: %+v", before)
	}

	a.Session.Messages[0].Content = strings.Repeat("界", 400) + "b"
	a.notice = ""
	told(t, a)
	after := a.latestUserStatus()
	if after["text"] != text || after["id"] == before["id"] || a.notice != after["id"] {
		t.Fatal("suffix edit did not announce a new exact identity with the same preview")
	}
	navigation, focus, window := *a.conversationView, a.focus, a.windowID
	a.jumpMessage(before["id"].(string))
	if !strings.Contains(a.notice, "no longer available") || !reflect.DeepEqual(navigation, *a.conversationView) || a.focus != focus || a.windowID != window {
		t.Fatal("old preview address jumped to edited source")
	}

	a.Session.Messages[0].Content = strings.Repeat("\xffx", 512)
	malformed := a.latestUserStatus()
	if value := malformed["text"].(string); len(value) > 1024 || !utf8.ValidString(value) || malformed["truncated"] != true {
		t.Fatal("UTF-8 replacement exceeded the published byte bound")
	}
	a.Session.Messages[0].Content = ""
	if latest := a.latestUserStatus(); latest == nil || latest["text"] != "" || latest["truncated"] != false {
		t.Fatal("empty sent prompt was lost")
	}
	a.Session.Messages = nil
	told(t, a)
	if a.notice != "none" || a.latestUser.content != "" {
		t.Fatal("removed history retained a latest message")
	}
}

func TestWorkingStatusAloneAnnouncesLuaTransitions(t *testing.T) {
	a := pluginFixture(t, inlineTools+`wraith.events.on("status_changed", function(ctx)
	assert(wraith.capabilities.activity_status)
	wraith.notify(tostring(ctx.status.working) .. ":" .. ctx.status.activity)
end)`)
	a.visualMode = "visual"
	a.generation, a.agentStopped = session.ID(), false
	told(t, a)
	if a.notice != "false:" {
		t.Fatal("idle working status missing")
	}
	a.queueCalls([]session.Call{{Name: "lookup", Arguments: []byte(`{"key":"alpha"}`)}})
	first := a.runCall()
	told(t, a)
	if a.notice != "true:running lookup" {
		t.Fatalf("Lua did not receive active inline working status: notice=%q call=%+v stopped=%t", a.notice, a.made(), a.agentStopped)
	}
	for _, width := range []int{50, 100} {
		a.width, a.height, a.Config.Tips, a.notice = width, 30, false, "4 characters copied"
		g := a.geometry()
		row := strings.Split(ansi.Strip(a.View()), "\n")[g.noticeRow]
		if a.busy || !strings.Contains(row, "4 characters copied · "+workingText[0]+" running lookup") {
			t.Fatalf("inline activity missing from native notice: %q", row)
		}
	}
	told(t, a)
	before := a.statusMark()
	a.notice = "visual frame only"
	for _, frame := range []int{3, 8} {
		a.frame = a.workingSince + frame
		told(t, a)
		view := a.View()
		row := strings.Split(ansi.Strip(view), "\n")[a.geometry().noticeRow]
		at := strings.Index(row, "running lookup")
		if at < 0 {
			t.Fatal("inline activity disappeared")
		}
		screen := terminal.NewScreen(a.width, a.height, 0)
		screen.Feed([]byte(strings.ReplaceAll(view, "\n", "\r\n")))
		tint := a.Config.Palette().Accent
		if frame == 3 {
			tint = a.Config.Palette().FG
		}
		if screen.Cells[a.geometry().noticeRow][ansi.StringWidth(row[:at])].Style.FG != color(tint, false) {
			t.Fatal("real inline activity did not shine")
		}
		if a.statusMark() != before || a.notice != "visual frame only" {
			t.Fatal("animation emitted a semantic status event")
		}
	}

	runWorkspace(t, a, first, func(ctx context.Context, loop func(func() tea.Cmd)) error {
		return settled(ctx, loop, func() bool { return a.made() != nil && a.made().result != nil && a.notice == "false:" })
	})
	if a.notice != "false:" || a.busy || a.phase != "" || len(a.Session.Messages) != 0 {
		t.Fatal("working-only completion did not reach Lua without changing the existing status")
	}
}

func TestWorkingStatusDistinguishesExecutionAndDecisions(t *testing.T) {
	for _, tt := range []struct {
		name   string
		state  conversation
		waited bool
		want   bool
	}{
		{"idle", conversation{}, false, false},
		{"judge with proposal", conversation{busy: true, proposal: &proposal{}}, false, true},
		{"direct command output", conversation{busy: true, executing: true, popup: &menu{Kind: "run-output"}}, false, true},
		{"stream inspected", conversation{busy: true, inspection: &menu{}}, false, true},
		{"policy worker", conversation{policyCancel: func() {}, proposal: &proposal{}, popup: &menu{Kind: "command-policy"}}, false, true},
		{"stopped before final", conversation{busy: true, agentStopped: true}, true, false},
		{"held approval", conversation{held: &question{}}, true, false},
		{"open approval", conversation{proposal: &proposal{}}, true, false},
		{"compaction decision", conversation{popup: &menu{Kind: "overflow", Asks: &question{owner: "room"}}}, true, false},
		{"compaction notes", conversation{popup: &menu{Kind: "compact-notes", Asks: &question{owner: "room"}}}, true, false},
		{"compacting", conversation{busy: true, compacting: true}, false, true},
		{"inline executing", conversation{calls: calling(&toolCall{})}, false, true},
		{"completed inline held by selection", conversation{calls: calling(&toolCall{result: &toolReplyMsg{}})}, false, false},
		{"read decision", conversation{calls: calling(&toolCall{returning: returning{asking: context.Background()}, result: &toolReplyMsg{read: &fileRead{}}})}, true, false},
		{"change decision", conversation{calls: calling(&toolCall{result: &toolReplyMsg{change: &fileChange{}}})}, true, false},
		{"pending intent", conversation{pendingAgent: true, modelWait: "pending"}, false, false},
		{"ending", conversation{busy: true, ending: "stop"}, true, false},
	} {
		t.Run(tt.name, func(t *testing.T) {
			if got := tt.state.workingStatus(tt.waited); got != tt.want {
				t.Fatalf("working=%t, want %t", got, tt.want)
			}
		})
	}
}

func TestWorkingStatusFollowsWaitedCommandOwnership(t *testing.T) {
	a := fixture(t)
	requests(a)
	a.Session.Messages = []session.Message{{Role: "user", Content: "run command"}}
	a.approve(proposal{Command: "sleep 30", Title: "CI completion", Continue: true})
	a.runApproved()
	if a.statusSnapshot()["working"] != true || a.statusSnapshot()["activity"] != "waiting for CI completion" || a.geometry().contextRow != 1 {
		t.Fatal("running waited command was not work")
	}
	for _, width := range []int{50, 100} {
		a.width, a.height, a.Config.Tips, a.notice = width, 30, false, "4 characters copied"
		g := a.geometry()
		row := strings.Split(ansi.Strip(a.View()), "\n")[g.noticeRow]
		if a.busy || !strings.HasPrefix(strings.TrimSpace(row), "4 characters copied · "+workingText[0]+" waiting for") {
			t.Fatalf("waited activity missing from native notice: %q", row)
		}
	}
	a.popup = &menu{Kind: "overflow", Asks: &question{owner: "room"}}
	if a.statusSnapshot()["working"] != false {
		t.Fatal("compaction decision counted its outstanding command as active assistant work")
	}
	a.popup = nil

	owner := a.shown
	other := &conversation{Session: session.New("other"), Client: a.Client}
	a.shown = other
	if a.statusSnapshot()["working"] != false || a.statusSnapshot()["activity"] != "" || a.latestUserStatus() != nil {
		t.Fatal("another conversation inherited a running command or prompt")
	}
	a.shown = owner
	a.within(other, func() tea.Cmd {
		if a.statusSnapshot()["working"] != true || a.statusSnapshot()["activity"] != "waiting for CI completion" || a.latestUserStatus()["text"] != "run command" || a.geometry().contextRow != 1 {
			t.Fatal("background callback replaced shown status")
		}
		return nil
	})
	owner.Variables = variables.NewSnapshot([]variables.Entry{{Name: "SERVICE", Value: "CI"}}, nil)
	a.within(other, func() tea.Cmd {
		if a.statusSnapshot()["activity"] != "waiting for wraith::SERVICE completion" {
			t.Fatal("activity used the background actor's private bindings")
		}
		return nil
	})
	a.backgroundWaited()
	drain(t, a)
	if status := a.statusSnapshot(); status["working"] != false || status["activity"] != "" || status["commands_running"].(int) != 1 || a.geometry().contextRow != -1 {
		t.Fatal("detached command was still counted as active assistant work")
	}
}

func TestLatestUserStatusSwitchesWithActualAgent(t *testing.T) {
	a := fixture(t)
	replies(a, func(string) string { return "finished" })
	a.Session.Messages = []session.Message{{Role: "user", Content: "root request"}, {Role: "assistant", Content: "root answer"}}
	a.width, a.height = 100, 30
	root := a.shown
	child := begin(t, a, conversationSpec{Prompt: "child task", Label: "scout"})
	admitted(t, a, child)
	a.watch(child.Session.ID)
	if latest := a.latestUserStatus(); latest["text"] != "child task" || !strings.HasPrefix(latest["id"].(string), child.Session.ID+":") || a.statusSnapshot()["working"] != true {
		t.Fatal("watched agent did not expose its own task and work")
	}
	region, native := a.contextRegion()
	if !native || region.Lines[0] != " › child task" || region.Links[0].Argument != workspaceMessageID(child.Session, 0) {
		t.Fatal("native strip did not follow the shown child source")
	}
	child.Variables = variables.NewSnapshot([]variables.Entry{{Name: "NAME", Value: "scout"}}, nil)
	if view := ansi.Strip(a.View()); !strings.Contains(view, "wraith::NAME  02") || strings.Contains(view, "WRAITH  02") {
		t.Fatal("watched child heading lost its redacted identity")
	}
	ended(t, a, child)
	if a.statusSnapshot()["working"] != false || a.geometry().contextRow != -1 {
		t.Fatal("finished child still working")
	}
	a.watch(root.Session.ID)
	if !strings.Contains(ansi.Strip(a.View()), workingText[0]+" WRAITH  02") {
		t.Fatal("returning to root retained the child heading")
	}
	if a.latestUserStatus()["text"] != "root request" || a.statusSnapshot()["working"] != false || a.geometry().contextRow != -1 {
		t.Fatal("returning to root retained child state")
	}
}
