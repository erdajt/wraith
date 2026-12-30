package ui

import (
	"reflect"
	"strings"
	"testing"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/erdajt/wraith/internal/plugin"
	"github.com/erdajt/wraith/internal/session"
)

func queryMessageID(t *testing.T, a *App, index int) string {
	t.Helper()
	input := workspaceQueryInput{scans: &workspaceScanStore{}, session: a.Session.Clone(), directory: a.Session.Directory,
		query: plugin.WorkspaceQuery{Kind: "sessions.messages", Options: plugin.WorkspaceOptions{From: int64(index), Limit: 1}}}
	result, err := input.run(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	return result.(map[string]any)["items"].([]any)[0].(map[string]any)["id"].(string)
}

func TestMessageJumpUsesQueryIdentityAndHoldsFocusedPane(t *testing.T) {
	a := pluginFixture(t, `wraith.commands.create("jump", function(ctx)
	wraith.action("message.jump", ctx.argument)
end)`)
	a.width, a.height = 100, 30
	a.Session.Messages = []session.Message{{Role: "user", Content: "first prompt"}}
	a.Prompt.Set("keep this draft")
	id := queryMessageID(t, a, 0)
	applyPluginEvents(t, a, a.runCommand("jump "+id))
	a.View()
	if a.follow || !a.jumpHold || a.focus != "chat" || a.chatCursor != 0 || a.rows[0].Section != "header" || a.Prompt.String() != "keep this draft" {
		t.Fatalf("short jump lost position: %+v", a.conversationView)
	}
	a.Session.Messages = append(a.Session.Messages, session.Message{Role: "assistant", Content: strings.Repeat("response\n", 80)})
	a.View()
	if a.follow || a.offset != 0 || a.selected != 0 {
		t.Fatal("growth moved the focused jump")
	}
	a.toEnd(a.windowID)
	if !a.follow || a.jumpHold {
		t.Fatal("returning to end retained jump hold")
	}
	a.windowAction("v")
	other := *a.windows[1]
	applyPluginEvents(t, a, a.runCommand("jump "+id))
	if a.windowID != 2 || a.selected != 0 || a.chatCursor != 0 || a.follow || !reflect.DeepEqual(other, *a.windows[1]) {
		t.Fatal("append-only ID or selected pane changed")
	}
	a.stepMessage(1)
	if a.jumpHold || a.selected != 1 {
		t.Fatal("legacy message navigation retained hold")
	}
	a.runAction("message.jump", id)
	a.focus = "prompt"
	a.Session.Messages = append(a.Session.Messages, session.Message{Role: "user", Content: "next"})
	a.windowAction("o")
	a.View()
	if a.follow || !a.jumpHold || a.offset != 0 {
		t.Fatal("inactive-pane growth lost explicit jump hold")
	}
	a.toEnd(a.windowID)
	if !a.follow || a.jumpHold {
		t.Fatal("returning to tail retained inactive jump hold")
	}
}

func TestMessageJumpRefusalsPreserveNavigation(t *testing.T) {
	a := fixture(t)
	a.Session.Messages = []session.Message{
		{Role: "user", Content: "first"},
		{Role: "assistant", Content: strings.Repeat("reply\n", 80)},
		{Role: "notice", Evidence: &session.Evidence{ID: "job", Kind: "started", Command: "id"}},
		{Role: "notice", Evidence: &session.Evidence{ID: "job", Kind: "result", Command: "id"}},
	}
	a.View()
	id, hidden := queryMessageID(t, a, 0), queryMessageID(t, a, 2)
	a.focus, a.visualMode, a.visualRow, a.chatCursor, a.offset, a.follow = "chat", "visual", 2, 3, 1, false
	before, window := *a.conversationView, a.windowID
	for _, rejected := range []string{"", "other:0:abc", a.Session.ID + ":999:abc", id + "x", hidden} {
		a.runAction("message.jump", rejected)
		if !reflect.DeepEqual(before, *a.conversationView) || a.windowID != window || a.focus != "chat" {
			t.Fatalf("refused jump changed navigation: %q", rejected)
		}
	}
	a.Session.Messages[0].Content = "changed"
	a.runAction("message.jump", id)
	if !reflect.DeepEqual(before, *a.conversationView) {
		t.Fatal("stale message navigated")
	}
	id = queryMessageID(t, a, 0)
	a.popup = &menu{Kind: "settings", Title: "settings"}
	a.runAction("message.jump", id)
	if a.popup == nil || !reflect.DeepEqual(before, *a.conversationView) {
		t.Fatal("action bypassed dialog ownership")
	}
	a.popup = nil
	hiddenOwner := *a.conversation
	a.within(&hiddenOwner, func() tea.Cmd { return a.runAction("message.jump", id) })
	if hiddenOwner.notice != "message is no longer available in this conversation" || !reflect.DeepEqual(before, *a.conversationView) || a.windowID != window {
		t.Fatal("hidden owner navigated using matching session data")
	}
}

func TestMessageJumpLeavesSurfacePaneAndRejectsStaleCallback(t *testing.T) {
	a := pluginFixture(t, `wraith.commands.create("jump", function(ctx)
	wraith.action("message.jump", ctx.argument)
end)
wraith.commands.create("say", function() wraith.notify("said") end)`)
	a.width, a.height = 120, 40
	a.Session.Messages = []session.Message{{Role: "user", Content: "target"}}
	id := queryMessageID(t, a, 0)
	native := a.windowID
	buffer := surfaceFixture(t, a, false)
	surface := surfaceWindowFixture(t, a, buffer.ID, true)
	a.runAction("message.jump", id)
	if a.windowID != native || a.selected != 0 {
		t.Fatal("jump did not choose an available conversation pane")
	}
	cmd := a.runCommand("jump " + id)
	a.focusWindow(surface)
	before := *a.conversationView
	nativeBefore := *a.windows[native]
	applyPluginEvents(t, a, cmd)
	if a.notice != "lua callback discarded after workspace changed" || a.windowID != surface || !reflect.DeepEqual(before, *a.conversationView) || !reflect.DeepEqual(nativeBefore, *a.windows[native]) {
		t.Fatalf("stale callback changed navigation or was not discarded: %s", a.notice)
	}
	cmd = a.runCommand("say")
	a.focusWindow(native)
	applyPluginEvents(t, a, cmd)
	if a.notice != "said" {
		t.Fatalf("a notice was discarded with the workspace it came from: %q", a.notice)
	}
	a.focusWindow(surface)
	a.windowAction("o")
	before = *a.conversationView
	a.runAction("message.jump", id)
	if a.windowID != surface || !reflect.DeepEqual(before, *a.conversationView) {
		t.Fatal("missing native pane changed navigation")
	}
}

// TestAReplyThatArrivesDoesNotKeepAConversationFromOpening when a package opens it by its id at the same moment.
func TestAReplyThatArrivesDoesNotKeepAConversationFromOpening(t *testing.T) {
	a := pluginFixture(t, `wraith.commands.create("open", function(ctx)
	wraith.commands.run("resume", { argument = ctx.argument })
end, "", { arguments = true })`)
	other := session.New("test-model")
	other.Messages = []session.Message{{Role: "user", Content: "from before"}}
	if err := a.Store.Save(other); err != nil {
		t.Fatal(err)
	}

	cmd := a.runCommand("open " + other.ID)
	a.Session.Messages = []session.Message{{Role: "assistant", Content: "arrived meanwhile"}}
	a.selected = 0
	applyPluginEvents(t, a, cmd)
	if a.Session.ID != other.ID {
		t.Fatalf("it did not open: %q", a.notice)
	}
}
