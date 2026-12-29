package ui

import (
	"bytes"
	"reflect"
	"strings"
	"testing"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/x/ansi"
	"github.com/erdajt/wraith/internal/plugin"
	"github.com/erdajt/wraith/internal/runner"
	"github.com/erdajt/wraith/internal/session"
	"github.com/erdajt/wraith/internal/terminal"
)

func TestResponseHeadingPaintKeepsRowsAndMouseSource(t *testing.T) {
	for _, size := range []struct {
		width int
		split bool
	}{{100, false}, {100, true}, {50, true}} {
		a := fixture(t)
		a.width, a.height, a.follow = size.width, 40, false
		a.Session.Messages = []session.Message{
			{Role: "user", Content: "old question"}, {Role: "assistant", Content: "old answer"},
			{Role: "user", Content: "a界é🙂z"}, {Role: "assistant", Content: "starting"},
			{Role: "user", Content: "legacy receipt", Evidence: &session.Evidence{Kind: "result"}},
		}
		a.busy, a.agentStopped, a.phase = true, false, "responding"
		a.partial = session.Message{Role: "assistant", Content: "continuing"}
		a.Config.Clipboard = nil
		if size.split {
			a.windowAction("v")
		}
		a.focus, a.follow, a.chatCursor, a.selected = "chat", false, -1, 3
		original := a.Session.Clone()
		pointer := nativeRowPointer(t, a, "body", 2)
		pointer.X++
		release := mouseDrag(t, a, pointer, 3)
		canonical := append([]rendered(nil), a.transcript(45)...)

		phases := len(a.windows)
		if size.width == 50 {
			phases = 0
		}

		var previous string
		for i, dots := range []string{"˙..", ".˙.", "..˙"} {
			step := 2 + i*5
			a.frame = a.workingSince + step
			view := a.View()
			plain := ansi.Strip(view)
			if strings.Count(plain, "responding"+dots) != phases || !strings.Contains(plain, workingText[0]+" WRAITH  02") || !strings.Contains(plain, workingText[a.workingFrame(true)]+" WRAITH  04") {
				t.Fatalf("wrong current answer or phase: %s", plain)
			}
			if step > 2 && view == previous {
				t.Fatal("active heading did not move")
			}
			previous = view
			if !reflect.DeepEqual(canonical, a.windowTranscript(a.conversationView, 45, true)) || !reflect.DeepEqual(original.Messages, a.Session.Messages) {
				t.Fatal("painting changed canonical rows or session messages")
			}
			screen := terminal.NewScreen(a.width, a.height, 0)
			screen.Feed([]byte(strings.ReplaceAll(view, "\n", "\r\n")))
			if screen.Cells[pointer.Y][pointer.X].Style.BG != color(a.Config.Palette().Second, true) {
				t.Fatal("animation lost the body selection")
			}

		}
		a.Update(release)
		if string(a.Prompt.Register) != "界é🙂" {
			t.Fatalf("animation changed copied text: %q", string(a.Prompt.Register))
		}

		for i, row := range a.rows {
			if row.Section == "header" && row.Message == 3 {
				a.chatCursor, a.chatColumn, a.selected = i, 0, 3
			}
		}
		screen := terminal.NewScreen(a.width, a.height, 0)
		screen.Feed([]byte(strings.ReplaceAll(a.View(), "\n", "\r\n")))
		found := false
		for _, pane := range a.mouseFrame {
			for y, row := range pane.rows {
				if row.source.section == "header" && row.source.message == 3 && pane.place.id == a.windowID {
					found = true
					cell := screen.Cells[pane.place.y+y][pane.place.x+6]
					if cell.Text != "W" || cell.Style.FG != color(a.Config.Palette().Accent, false) || !cell.Style.Bold {
						t.Fatalf("selected assistant heading lost emphasis: %+v selected=%d focus=%s split=%t", cell, a.selected, a.focus, size.split)
					}
				}
			}
		}

		if !found {
			t.Fatal("selected assistant heading was not painted")
		}

		a.Config.Animations = false
		before := a.View()
		a.frame += 9
		if after := a.View(); before != after || strings.Count(ansi.Strip(after), "responding...") != phases {
			t.Fatal("reduced motion did not freeze heading and dots")
		}
		a.Config.Animations, a.Config.Appearance.ResponseStatus = true, false
		if view := ansi.Strip(a.View()); strings.Contains(view, "responding...") || !strings.Contains(view, workingText[a.workingFrame(true)]+" WRAITH  04") {
			t.Fatal("hidden phase stopped the active butterfly")
		}
		for _, row := range canonical {
			if row.Section == "header" && (len(row.Copy) != 0 || strings.Contains(row.Text, "responding")) {
				t.Fatal("header decoration entered canonical copy data")
			}
		}
	}
}

func TestResponseHeadingGraphicsArrivalKeepsPressedPrompt(t *testing.T) {
	t.Setenv("WRAITH_IMAGES", "1")
	a := fixture(t)
	a.width, a.height, a.busy, a.agentStopped = 100, 30, true, false
	a.Session.Messages = []session.Message{{Role: "user", Content: "old prompt"}, {Role: "assistant", Content: "old answer"}, {Role: "user", Content: "original prompt"}}
	a.partial, a.phase = session.Message{Role: "assistant", Content: "answer"}, "responding"
	pointer := nativeRowPointer(t, a, "body", 2)
	canonical := append([]rendered(nil), a.conversationView.rows...)
	hits := append([]mouseRowHit(nil), a.mouseFrame[0].rows...)
	a.Update(pointer)

	a.frame = a.workingSince + 7
	var sent bytes.Buffer
	a.pictures = &sent
	a.sendPictures()
	view := a.View()
	if sent.Len() == 0 || !a.picturesSent[workingImageBase] || !a.picturesSent[workingImageBase+a.workingFrame(true)] || !strings.Contains(view, "\U0010eeee") {
		t.Fatal("static and live pictures did not reach actual heading paint")
	}
	screen := terminal.NewScreen(a.width, a.height, 0)
	screen.Feed([]byte(strings.ReplaceAll(view, "\n", "\r\n")))
	found := 0
	for _, pane := range a.mouseFrame {
		for y, row := range pane.rows {
			if row.source.section != "header" || row.source.message != 1 && row.source.message != 3 {
				continue
			}
			frame := 0
			if row.source.message == 3 {
				frame = a.workingFrame(true)
			}
			pic := plugin.SurfaceImage{ID: workingImageBase + frame, Columns: 3, Rows: 1}
			painted := strings.Split(view, "\n")[pane.place.y+y]
			cell := screen.Cells[pane.place.y+y][pane.place.x+2]
			if !strings.Contains(ansi.Strip(painted), pic.Lines()[0]) || cell.Style.FG != color(pic.Foreground(), false) {
				t.Fatal("assistant header did not paint its own static or live picture")
			}
			found++
		}
	}
	if found != 2 {
		t.Fatal("old and live assistant headers were not both painted")
	}
	if !reflect.DeepEqual(canonical, a.conversationView.rows) || !reflect.DeepEqual(hits, a.mouseFrame[0].rows) || a.mousePress == nil || a.mousePress.canceled {
		t.Fatal("graphics arrival changed canonical rows or press receipt")
	}
	pointer.Action = tea.MouseActionRelease
	a.Update(pointer)
	if a.popup == nil || a.popup.Kind != "fork" || a.popup.Fork.id != workspaceMessageID(a.Session, 2) {
		t.Fatal("graphics arrival lost the original edit target")
	}
}

func TestResponseHeadingRequiresCurrentAssistantWork(t *testing.T) {
	for _, state := range []string{"stream", "stopped", "compaction", "later user", "judge", "assistant policy", "user policy", "inline", "stale inline", "assistant execution", "user execution", "stale execution", "awaited", "held"} {
		t.Run(state, func(t *testing.T) {
			a := fixture(t)
			a.width, a.height, a.agentStopped, a.frame = 100, 30, false, 7
			a.Session.Messages = []session.Message{{Role: "user", Content: "request"}, {Role: "assistant", Content: "answer"}, {Role: "notice", Content: "receipt"}, {Role: "assistant", Content: "continued"}}
			jobs := commandActivity{here: 1, assistantWaited: true}
			want := 1
			switch state {
			case "stream", "stopped", "compaction":
				a.busy, a.phase, a.partial = true, "responding", session.Message{Role: "assistant"}
				if state == "stopped" {
					a.streamStopped, want = true, -1
				} else if state == "compaction" {
					a.compacting, want = true, -1
				}
			case "later user":
				a.Session.Messages = append(a.Session.Messages, session.Message{Role: "user", Content: "next"})
				want = -1
			case "judge":
				a.busy, a.phase = true, judgePhase
			case "assistant policy", "user policy":
				a.policyCancel, a.proposal = func() {}, &proposal{Continue: state == "assistant policy"}
				if !a.proposal.Continue {
					want = -1
				}
			case "inline", "stale inline":
				a.queueCalls([]session.Call{{Name: "lookup"}})
				a.taken().made = &toolCall{owner: a.conversation, session: a.Session.ID, generation: a.generation, cancel: func() {}}
				if state == "stale inline" {
					a.made().generation, want = "old", -1
				}
			case "assistant execution", "user execution", "stale execution":
				a.busy, a.executing = true, true
				a.activeRun = runner.Record{Session: a.Session.ID, Generation: a.generation, AgentRequested: state != "user execution"}
				if state != "assistant execution" {
					want = -1
				}
				if state == "stale execution" {
					a.activeRun.Generation = "old"
				}
			case "held":
				a.held, want = &question{}, -1
			}
			if got := a.activeAnswer(jobs); got != want {
				t.Fatalf("active answer=%d want=%d", got, want)
			}
		})
	}

	a := fixture(t)
	requests(a)
	a.width, a.height, a.frame = 100, 30, 7
	a.Session.Messages = []session.Message{{Role: "user", Content: "old prompt"}, {Role: "assistant", Content: "finished answer"}}
	a.approve(proposal{Command: "sleep 30", Title: "direct command"})
	a.runApproved()
	if len(a.jobs.Snapshot()) != 1 || a.activeRun.AgentRequested || a.activeAnswer(a.commandActivity(a.conversation)) != -1 {
		t.Fatal("direct user command animated an old answer")
	}
	a.popup = nil
	if !strings.Contains(ansi.Strip(a.View()), workingText[0]+" WRAITH  02") {
		t.Fatal("old answer did not retain its resting butterfly")
	}
}

func TestResponseHeadingFitsNarrowWidthsAndRuntimeSettings(t *testing.T) {
	a := pluginFixture(t, `wraith.commands.create("heading", function(ctx)
	wraith.config.set("appearance.response_status", ctx.argument == "on")
	wraith.config.set("appearance.activity_shine", ctx.argument == "on")
end)`)
	a.width, a.height, a.busy, a.agentStopped = 50, 30, true, false
	a.Session.Model, a.Session.Provider = a.Config.Model, a.Config.Provider
	a.Session.Messages = []session.Message{{Role: "user", Content: "question"}}
	a.partial, a.phase = session.Message{Role: "assistant", Content: "answer"}, "connecting to the service with a very long name"
	if view := ansi.Strip(a.View()); !strings.Contains(view, "WRAITH  02 · connecting") || !strings.Contains(view, "...") {
		t.Fatal("narrow heading lost its phase or fixed dot cells")
	}
	for _, width := range []int{3, 4, 5, 8, 9, 12, 50} {
		text := messageHeading("界é界", a.partial, 2, false, width, -1, workingText[0], "", a.Config.Palette())
		if ansi.StringWidth(text) > width || text != "" && !strings.HasPrefix(ansi.Strip(text), workingText[0]+" ") || strings.Contains(ansi.Strip(text), "e…") {
			t.Fatalf("width %d split the icon or grapheme: %q", width, text)
		}
	}

	a.busy = false
	applyPluginEvents(t, a, a.runCommand("heading off"))
	a.busy = true
	view := ansi.Strip(a.View())
	if a.Config.Appearance.ActivityShine || a.Config.Appearance.ResponseStatus || strings.Contains(view, "02 · connecting") {
		t.Fatalf("runtime setting did not hide header activity: enabled=%t notice=%q", a.Config.Appearance.ResponseStatus, a.notice)
	}
	a.busy = false
	applyPluginEvents(t, a, a.runCommand("heading on"))
	a.busy = true
	if !a.Config.Appearance.ActivityShine || !a.Config.Appearance.ResponseStatus || !strings.Contains(ansi.Strip(a.View()), "02 · connecting") {
		t.Fatal("runtime setting did not restore header activity")
	}
	a.settingsCategory("appearance")
	found := false
	for _, item := range a.popup.Items {
		if item.Value == "appearance.response_status" {
			found = item.Detail == "true"
		}
	}
	if !found {
		t.Fatal("appearance settings lost the actual header setting")
	}
}
