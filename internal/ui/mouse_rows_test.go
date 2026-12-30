package ui

import (
	"reflect"
	"strings"
	"testing"
	"time"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/erdajt/wraith/internal/keymap"
	"github.com/erdajt/wraith/internal/plugin"
	"github.com/erdajt/wraith/internal/session"
)

func nativeRowPointer(t *testing.T, a *App, section string, message int) tea.MouseMsg {
	t.Helper()
	a.View()
	for _, pane := range a.mouseFrame {
		for y, row := range pane.rows {
			if row.source.section == section && row.source.message == message {
				return tea.MouseMsg{X: pane.place.x + 3, Y: pane.place.y + y, Action: tea.MouseActionPress, Button: tea.MouseButtonLeft}
			}
		}
	}
	t.Fatalf("no painted %s row for message %d", section, message)
	return tea.MouseMsg{}
}

func TestNativeRowReleaseRetainsOriginalAction(t *testing.T) {
	for _, change := range []string{"tick", "append", "legacy", "motion", "replace press", "wrong release", "source restored", "popup", "completion", "resize", "reset", "prompt replacement", "keyboard", "disabled", "float", "agent"} {
		t.Run(change, func(t *testing.T) {
			a := pluginFixture(t, "")
			a.width, a.height, a.focus = 100, 30, "prompt"
			a.Prompt.Set("unsent draft")
			a.Session.Messages = []session.Message{{Role: "user", Content: "original prompt"}, {Role: "assistant", Content: "answer"}}
			id, draft, target := a.Session.ID, a.Prompt.String(), workspaceMessageID(a.Session, 0)
			pointer := nativeRowPointer(t, a, "body", 0)
			before := *a.conversationView
			a.Update(pointer)
			if a.mousePress == nil || a.mousePress.canceled || a.popup != nil || a.focus != "prompt" || !reflect.DeepEqual(before, *a.conversationView) {
				t.Fatal("press did not capture without acting")
			}

			switch change {
			case "tick":
				a.Update(tick(time.Now()))
			case "append":
				a.Session.Messages = append(a.Session.Messages, session.Message{Role: "assistant", Content: "later"})
				a.Update(nil)
				a.View()
			case "motion":
				motion := pointer
				motion.X++
				motion.Action = tea.MouseActionMotion
				a.Update(motion)
			case "replace press":
				a.Update(pointer)
			case "wrong release":
				right := pointer
				right.Action, right.Button = tea.MouseActionRelease, tea.MouseButtonRight
				a.Update(right)
				if a.mousePress == nil || !a.mousePress.canceled {
					t.Fatal("wrong release abandoned gesture ownership")
				}
			case "source restored":
				a.Session.Messages[0].Content = "different prompt"
				a.Update(nil)
				a.Session.Messages[0].Content = "original prompt"
			case "popup":
				a.popup = &menu{Kind: "settings"}
				a.Update(nil)
				a.popup = nil
			case "completion":
				a.Prompt.Set("/he")
				a.Update(nil)
				a.Prompt.Set(draft)
			case "resize":
				a.Update(tea.WindowSizeMsg{Width: 99, Height: 30})
				a.Update(tea.WindowSizeMsg{Width: 100, Height: 30})
			case "reset":
				a.resetChatNavigation()
			case "prompt replacement":
				a.resetPrompt(draft)
			case "keyboard":
				a.Update(tea.KeyMsg{Type: tea.KeyEsc})
			case "disabled":
				a.Config.Appearance.Mouse = false
				a.Update(nil)
				a.Config.Appearance.Mouse = true
			case "agent":
				replies(a, func(string) string { return "finished" })
				root := a.shown
				child := begin(t, a, conversationSpec{Prompt: "task", Label: "scout"})
				a.watch(child.Session.ID)
				a.Update(nil)
				a.watch(root.Session.ID)
			case "float":
				buffer := surfaceFixture(t, a, false)
				handle := surfaceWindowFixture(t, a, buffer.ID, false)
				window := a.windows[handle].surface.window
				window.Kind, window.Area, window.Width, window.Height = "float", "screen", 20, 8
				if err := a.applySurfaceMutation(a.plugins, plugin.SurfaceMutation{Operation: "window.configure", ID: window.ID, Owner: window.Owner, Lease: a.plugins.Surfaces().OwnerLease(window.Owner), Expected: window.Revision, Window: &window}); err != nil {
					t.Fatal(err)
				}
				a.Update(nil)
				if err := a.closeSurfaceWindow(window.ID); err != nil {
					t.Fatal(err)
				}
			}

			pointer.Action = tea.MouseActionRelease
			if change == "legacy" {
				pointer.Button = tea.MouseButtonNone
			}
			before, window, focus := *a.conversationView, a.windowID, a.focus
			if press := a.mousePress; press != nil && press.canceled && (press.pane.owner != nil || press.pane.view != nil || press.pane.input != nil || press.hit != (mouseRowHit{})) {
				t.Fatal("canceled tombstone retained its source owner")
			}
			a.Update(pointer)
			want := change == "tick" || change == "append" || change == "legacy"
			if (a.popup != nil) != want || a.mousePress != nil || a.Session.ID != id || a.Prompt.String() != draft {
				t.Fatalf("release changed wrong destination or draft: popup=%v, notice=%q", a.popup, a.notice)
			}
			if !want && change != "motion" && (!reflect.DeepEqual(before, *a.conversationView) || window != a.windowID || focus != a.focus) {
				t.Fatal("canceled release changed navigation or focus")
			}
			if change == "motion" && (a.focus != "chat" || string(a.Prompt.Register) != "r") {
				t.Fatal("drag returning to its origin did not copy only the original cell")
			}
			if want {
				if a.popup.Kind != "fork" || a.popup.Fork.id != target {
					t.Fatal("clicked prompt did not reach its guarded edit menu")
				}
				a.Update(tea.KeyMsg{Type: tea.KeyEsc})
				a.Update(pointer)
				if a.popup != nil || a.Session.ID != id || a.Prompt.String() != draft {
					t.Fatal("cancel or repeated release changed the conversation")
				}
			}
		})
	}
}

func TestNativeDraftReleaseAllowsGrowthButNotReplacement(t *testing.T) {
	for _, replace := range []bool{false, true} {
		a := fixture(t)
		a.width, a.height = 100, 30
		a.busy = true
		a.partial = session.Message{Role: "assistant", Content: `wraith-tool {"tool":"extension","name":"request_command","arguments":{"command":"old"}}`}
		draftsCommands(a).startDrafts(nil)
		show(a, a.partial.Content)
		pointer := nativeRowPointer(t, a, "draft-body", 0)
		a.Update(pointer)
		if replace {
			draftsCommands(a).startDrafts(nil)
		}
		show(a, `wraith-tool {"tool":"extension","name":"request_command","arguments":{"command":"old and new"}}`)
		a.Update(nil)
		a.View()
		pointer.Action = tea.MouseActionRelease
		a.Update(pointer)
		if (a.inspection != nil) == replace {
			t.Fatal("draft release lost same-source growth or opened a replacement")
		}
		if !replace && a.inputReader().Buffer.String() != "old and new" {
			t.Fatal("live preview opened stale content")
		}
	}
}

func TestNativeRowNeedsFreshPaintAfterCover(t *testing.T) {
	a := fixture(t)
	a.width, a.height = 100, 30
	a.Session.Messages = []session.Message{{Role: "user", Content: "prompt"}}
	pointer := nativeRowPointer(t, a, "body", 0)
	a.popup = &menu{Kind: "settings"}
	a.Update(nil)
	a.popup = nil
	a.Update(nil)
	a.Update(pointer)
	pointer.Action = tea.MouseActionRelease
	a.Update(pointer)
	if a.popup != nil {
		t.Fatal("uncovered old frame admitted a click")
	}

	pointer = nativeRowPointer(t, a, "body", 0)
	a.Update(pointer)
	pointer.Action = tea.MouseActionRelease
	a.Update(pointer)
	if a.popup == nil || a.popup.Kind != "fork" {
		t.Fatal("freshly painted prompt could not be edited")
	}
}

func TestNativeRowSourceChangesStayCanceledWithoutPaint(t *testing.T) {
	for _, change := range []string{"body", "shown", "evidence", "page", "stats", "fold", "reason", "superseded", "large tick"} {
		t.Run(change, func(t *testing.T) {
			a := fixture(t)
			a.width, a.height, a.focus = 100, 30, "prompt"
			a.Prompt.Set("unsent")
			e := session.Evidence{ID: "123456781234567812345678", Kind: "waiting", Command: "printf x", Output: "one", Stats: &session.OutputStats{}, Page: &session.OutputPage{Lines: []session.OutputLine{{Number: 1, Text: "one"}}}}
			a.Session.Messages = []session.Message{saved(`wraith-tool {"tool":"extension","name":"request_command","arguments":{"command":"printf x","reason":"first"}}`), e.Message()}
			section, index := "activity", 1
			if change == "body" {
				a.Session.Messages = []session.Message{{Role: "assistant", Content: "body"}}
				section, index = "body", 0
			} else if change == "large tick" {
				a.Session.Messages[1].Evidence.Output = strings.Repeat("x", mouseCopyBytes+1)
			}
			pointer := nativeRowPointer(t, a, section, index)
			a.Update(pointer)
			if a.mousePress == nil || a.mousePress.canceled {
				t.Fatal("source action was not admitted")
			}
			before := a.Session.Clone()
			switch change {
			case "body":
				a.Session.Messages[0].Content = "other"
			case "shown":
				a.Session.Messages[1].Shown = "other"
			case "evidence":
				a.Session.Messages[1].Evidence.Output = "other"
			case "page":
				a.Session.Messages[1].Evidence.Page.Lines[0].Text = "other"
			case "stats":
				a.Session.Messages[1].Evidence.Stats.ElapsedMS = 1000
			case "fold":
				a.toggleThinking(1)
			case "reason":
				a.Session.Messages[0] = saved(`wraith-tool {"tool":"extension","name":"request_command","arguments":{"command":"printf x","reason":"changed"}}`)
			case "superseded":
				a.Session.Messages = append(a.Session.Messages, session.Evidence{ID: e.ID, Kind: "finished"}.Message())
			}
			a.Update(tick(time.Now()))
			a.Session = before
			if change == "fold" {
				a.toggleThinking(1)
			}
			pointer.Action = tea.MouseActionRelease
			a.Update(pointer)
			if a.activityOpen(index) != (change == "large tick") || a.focus != map[bool]string{true: "chat", false: "prompt"}[change == "large tick"] {
				t.Fatal("source mutation was revived, or large stationary action was disabled")
			}
		})
	}
}

func TestNativeWaitingRowOpensOnlyItsCapturedPermission(t *testing.T) {
	for _, replace := range []bool{false, true} {
		a := pluginFixture(t, gatedTools+strings.Replace(putToTheUser, "safe = ", `row = "do the work", safe = `, 1))
		a.gates = nil
		a.width, a.height = 100, 30
		a.generation, a.agentStopped = session.ID(), false
		asksAbout(t, a, "alpha")
		pointer := nativeRowPointer(t, a, "waiting", -1)
		a.Update(pointer)
		if a.popup != nil || a.mousePress == nil || a.mousePress.canceled {
			t.Fatal("waiting press did not retain permission")
		}
		if replace {
			a.dropCalls()
			pump(t, a, "the end of the first question", func() bool { return a.held == nil })
			asksAbout(t, a, "beta")
		}
		held, call := a.held, a.taken()
		pointer.Action = tea.MouseActionRelease
		a.Update(pointer)
		if replace && (a.popup != nil || a.held != held || a.taken() != call) || !replace && (a.asking() == nil || a.taken() != call || a.held != nil) {
			t.Fatal("release opened a replacement permission or lost the original")
		}
	}
}

func TestNativeRowCanceledByDelayedInput(t *testing.T) {
	for _, delivery := range []string{"mapping", "queued"} {
		t.Run(delivery, func(t *testing.T) {
			a := fixture(t)
			a.width, a.height = 100, 30
			a.Session.Messages = []session.Message{{Role: "user", Content: "original"}}
			a.Config.Keymaps = []keymap.Binding{{Mode: "prompt.insert", Keys: "x", Input: "z"}, {Mode: "prompt.insert", Keys: "xy", Input: "q"}}
			var err error
			a.keymaps, err = a.buildKeymaps(a.Config)
			if err != nil {
				t.Fatal(err)
			}
			if delivery == "mapping" {
				a.key(key("x"))
			}

			pointer := nativeRowPointer(t, a, "body", 0)
			a.Update(pointer)
			if a.mousePress == nil || a.mousePress.canceled {
				t.Fatal("delayed-input fixture did not admit its press")
			}
			if delivery == "mapping" {
				a.Update(keymapTimeoutMsg(a.keySerial))
			} else {
				a.Update(queuedKeysMsg{Keys: []tea.KeyMsg{key("z")}, Owner: a.keyOwner(), Raw: true})
			}
			pointer.Action = tea.MouseActionRelease
			a.Update(pointer)
			if a.popup != nil || a.focus != "prompt" || a.Prompt.String() != "z" {
				t.Fatal("delayed input was lost or retained a stale row action")
			}
		})
	}
}

func TestNativeThinkingHeadingTogglesOnRelease(t *testing.T) {
	a := fixture(t)
	a.width, a.height = 100, 30
	a.Session.Messages = []session.Message{{Role: "assistant", Content: "answer", Thinking: "reasoning"}}
	pointer := nativeRowPointer(t, a, "thinking-header", 0)
	before := a.thinkingOpen(0)
	a.Update(pointer)
	if a.thinkingOpen(0) != before {
		t.Fatal("press toggled thinking")
	}
	pointer.Action = tea.MouseActionRelease
	a.Update(pointer)
	if a.thinkingOpen(0) == before {
		t.Fatal("release did not toggle thinking")
	}
}
