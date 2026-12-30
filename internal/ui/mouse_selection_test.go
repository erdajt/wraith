package ui

import (
	"os"
	"reflect"
	"strings"
	"testing"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/erdajt/wraith/internal/keymap"
	"github.com/erdajt/wraith/internal/ollama"
	"github.com/erdajt/wraith/internal/plugin"
	"github.com/erdajt/wraith/internal/session"
	"github.com/erdajt/wraith/internal/terminal"
)

func mouseDrag(t *testing.T, a *App, pointer tea.MouseMsg, distance int) tea.MouseMsg {
	t.Helper()
	a.Update(pointer)
	if a.mousePress == nil || a.mousePress.selection == nil {
		t.Fatal("painted source did not admit selection")
	}
	pointer.X += distance
	pointer.Action = tea.MouseActionMotion
	a.Update(pointer)
	if a.mousePress.canceled || !a.mousePress.moved {
		t.Fatal("motion did not promote original press")
	}
	pointer.Action = tea.MouseActionRelease
	return pointer
}

func TestMouseDragPaintFocusAndClipboard(t *testing.T) {
	a := fixture(t)
	a.width, a.height = 120, 32
	a.Session.Messages = []session.Message{{Role: "user", Content: "a界é🙂z"}, {Role: "assistant", Content: "answer"}}
	a.windowAction("v")
	other := a.conversationView
	a.focus, a.notice = "prompt", "keep this row"
	a.Prompt.Set("unsent draft")
	a.Prompt.Register = []rune("previous")
	mode := a.Prompt.Mode
	pointer := nativeRowPointer(t, a, "body", 0)
	pointer.X++ // second painted cell of the wide character
	before := *other
	place := a.mouseFrame[0].place
	offset := a.windows[place.id].offset
	dir := t.TempDir()
	a.Config.Clipboard = []string{"/bin/sh", "-c", `cat > "$1/text"; printf x >> "$1/starts"`, "copy", dir}
	release := mouseDrag(t, a, pointer, 3)
	if a.windowID != place.id || a.offset != offset || a.follow || !a.jumpHold || a.notice != "keep this row" || a.Prompt.String() != "unsent draft" || a.Prompt.Mode != mode || string(a.Prompt.Register) != "previous" || !reflect.DeepEqual(before, *other) {
		t.Fatal("drag changed viewport, other pane, draft, mode or register")
	}
	screen := terminal.NewScreen(a.width, a.height, 0)
	screen.Feed([]byte(strings.ReplaceAll(a.View(), "\n", "\r\n")))
	p := a.Config.Palette()
	for _, x := range []int{place.x + 3, place.x + 4, place.x + 5} {
		if screen.Cells[pointer.Y][x].Style.BG != color(p.Second, true) {
			t.Fatalf("selected grapheme cell %d missing highlight: %+v", x, screen.Cells[pointer.Y][x])
		}
	}
	for _, x := range []int{place.x, place.x + 2, place.x + 8} {
		if screen.Cells[pointer.Y][x].Style.BG == color(p.Second, true) {
			t.Fatalf("unselected margin or neighbor %d was highlighted", x)
		}
	}
	_, command := a.Update(release)
	if command == nil || string(a.Prompt.Register) != "界é🙂" || a.notice != "4 characters copied to wraith register" || a.popup != nil || a.mousePress != nil {
		t.Fatalf("release did not copy literal selection: %q, %q", string(a.Prompt.Register), a.notice)
	}
	a.Update(command())
	a.Update(release)
	text, err := os.ReadFile(dir + "/text")
	starts, startErr := os.ReadFile(dir + "/starts")
	if err != nil || startErr != nil || string(text) != "界é🙂" || string(starts) != "x" || a.notice != "4 characters copied" {
		t.Fatalf("clipboard bytes/count/once: %q %q %q %v/%v", text, starts, a.notice, err, startErr)
	}
}

func TestMouseRetainedSelectionRespectsMappedInput(t *testing.T) {
	for _, change := range []string{"y", "mapped", "timeout", "noop", "stale", "navigation"} {
		t.Run(change, func(t *testing.T) {
			a := fixture(t)
			a.width, a.height = 90, 30
			a.Config.Clipboard, a.Config.Appearance.MouseAutoCopy = nil, false
			a.Session.Messages = []session.Message{{Role: "assistant", Content: "```text\nalpha beta\n```"}}
			a.Config.Keymaps = []keymap.Binding{{Mode: "chat.normal", Keys: "x", Input: "y"}, {Mode: "chat.normal", Keys: "y", Action: "noop"}}
			if change == "timeout" || change == "stale" {
				a.Config.Keymaps = append(a.Config.Keymaps, keymap.Binding{Mode: "chat.normal", Keys: "xy", Input: "j"})
			}
			if change == "y" {
				a.Config.Keymaps = nil
			}
			var err error
			a.keymaps, err = a.buildKeymaps(a.Config)
			if err != nil {
				t.Fatal(err)
			}
			pointer := nativeRowPointer(t, a, "body", 0)
			pointer.Y++    // skip the opening fence
			pointer.X += 3 // skip the code gutter and first two letters
			release := mouseDrag(t, a, pointer, 2)
			a.Update(release)
			if a.mouseSelection == nil || string(a.Prompt.Register) != "" || a.clipboard != (clipboardState{}) {
				t.Fatal("disabled auto-copy changed clipboard/register or lost selection")
			}
			if change == "stale" {
				a.Session.Messages[0].Content = "changed"
				a.Update(nil)
				a.Session.Messages[0].Content = "```text\nalpha beta\n```"
				a.View()
				if a.mouseSelection == nil || a.mouseSelection.snapshot != nil {
					t.Fatal("stale selection retained source or lost invalid intent")
				}
			}
			input := "x"
			if change == "y" || change == "noop" {
				input = "y"
			} else if change == "navigation" {
				input = "j"
			}
			notice := a.notice
			a.Update(key(input))
			if change == "timeout" || change == "stale" {
				if a.notice != notice || len(a.keyPending) == 0 {
					t.Fatal("pending mapping changed its selection geometry")
				}
				a.Update(keymapTimeoutMsg(a.keySerial))
			}
			want := ""
			if change == "y" || change == "mapped" || change == "timeout" {
				want = "pha"
			}
			if string(a.Prompt.Register) != want || a.chatMotionPending != "" || a.mouseSelection != nil {
				t.Fatalf("mapped selection copied or yanked wrong text: %q, pending %q", string(a.Prompt.Register), a.chatMotionPending)
			}
		})
	}
}

func TestMousePressAppendBeforeMotionKeepsCopyOnly(t *testing.T) {
	for _, drag := range []bool{false, true} {
		a := fixture(t)
		a.width, a.height, a.busy = 90, 30, true
		a.Config.Clipboard = nil
		a.partial = session.Message{Role: "assistant", Content: "first"}
		draftsCommands(a).startDrafts(nil)
		pointer := nativeRowPointer(t, a, "body", 0)
		a.Update(pointer)
		a.partial.Content += " more"
		a.Update(nil)
		a.View()
		if a.mousePress == nil || a.mousePress.canceled || a.mousePress.action || a.mousePress.selection == nil {
			t.Fatal("received append did not separate stationary action from copy")
		}
		if drag {
			pointer.Action, pointer.X = tea.MouseActionMotion, pointer.X+2
			a.Update(pointer)
		}
		pointer.Action = tea.MouseActionRelease
		a.Update(pointer)
		want := ""
		if drag {
			want = "irs"
		}
		if string(a.Prompt.Register) != want || !drag && a.focus != "prompt" {
			t.Fatal("old click acted, or append-valid drag was lost")
		}
	}
}

func TestMouseSelectionInvalidationPrecedesPaintAndCopy(t *testing.T) {
	for _, change := range []string{"source", "resize", "cover", "wheel", "reset", "disabled"} {
		t.Run(change, func(t *testing.T) {
			a := pluginFixture(t, "")
			a.width, a.height = 90, 30
			a.Config.Clipboard, a.Config.Appearance.MouseAutoCopy = nil, false
			a.Session.Messages = []session.Message{{Role: "assistant", Content: "alpha beta"}}
			pointer := nativeRowPointer(t, a, "body", 0)
			release := mouseDrag(t, a, pointer, 2)
			a.Update(release)
			if a.mouseSelection == nil || a.mouseSelection.snapshot == nil {
				t.Fatal("selection not retained before invalidation")
			}
			switch change {
			case "source":
				a.Session.Messages[0].Content = "other text"
				a.Update(nil)
				a.Session.Messages[0].Content = "alpha beta"
			case "resize":
				a.Update(tea.WindowSizeMsg{Width: 89, Height: 30})
				a.Update(tea.WindowSizeMsg{Width: 90, Height: 30})
			case "cover":
				buffer := surfaceFixture(t, a, false)
				handle := surfaceWindowFixture(t, a, buffer.ID, false)
				window := a.windows[handle].surface.window
				window.Kind, window.Area, window.Width, window.Height = "float", "screen", 20, 8
				if err := a.applySurfaceMutation(a.plugins, plugin.SurfaceMutation{Operation: "window.configure", ID: window.ID, Owner: window.Owner, Lease: a.plugins.Surfaces().OwnerLease(window.Owner), Expected: window.Revision, Window: &window}); err != nil {
					t.Fatal(err)
				}
				a.Update(nil)
			case "wheel":
				pointer.Button = tea.MouseButtonWheelUp
				a.Update(pointer)
			case "reset":
				a.resetChatNavigation()
			case "disabled":
				a.Config.Appearance.Mouse = false
				a.Update(nil)
				a.Config.Appearance.Mouse = true
			}
			screen := terminal.NewScreen(a.width, a.height, 0)
			screen.Feed([]byte(strings.ReplaceAll(a.View(), "\n", "\r\n")))
			if screen.Cells[pointer.Y][pointer.X].Style.BG == color(a.Config.Palette().Second, true) {
				t.Fatal("invalid source painted a selection for another frame")
			}
			if change == "reset" || change == "wheel" || change == "cover" {
				if a.mouseSelection != nil && a.mouseSelection.snapshot != nil {
					t.Fatal("new operation retained detached selection data")
				}
				return
			}
			a.Update(key("y"))
			if len(a.Prompt.Register) != 0 || a.chatMotionPending != "" || a.mouseSelection != nil {
				t.Fatal("invalid source copied or fell through to ordinary yank")
			}
		})
	}
}

func TestMouseCopyRuntimeSetting(t *testing.T) {
	a := pluginFixture(t, `wraith.commands.create("autocopy", function(ctx)
	wraith.config.set("appearance.mouse_auto_copy", ctx.argument == "on")
end)`)
	a.width, a.height = 90, 30
	a.Session.Model, a.Session.Provider = a.Config.Model, a.Config.Provider
	a.Config.Clipboard = nil
	a.Session.Messages = []session.Message{{Role: "assistant", Content: "alpha beta"}}
	if !a.Config.Appearance.MouseAutoCopy {
		t.Fatal("auto-copy default is disabled")
	}
	applyPluginEvents(t, a, a.runCommand("autocopy off"))
	if a.Config.Appearance.MouseAutoCopy {
		t.Fatal("Lua setting did not disable auto-copy")
	}
	pointer := nativeRowPointer(t, a, "body", 0)
	a.Update(mouseDrag(t, a, pointer, 2))
	if len(a.Prompt.Register) != 0 || a.mouseSelection == nil {
		t.Fatal("runtime setting did not leave a selection for y")
	}
	a.Update(key("esc"))
	applyPluginEvents(t, a, a.runCommand("autocopy on"))
	pointer = nativeRowPointer(t, a, "body", 0)
	a.Update(mouseDrag(t, a, pointer, 2))
	if !a.Config.Appearance.MouseAutoCopy || string(a.Prompt.Register) != "lph" {
		t.Fatalf("runtime setting did not restore auto-copy: enabled=%t register=%q notice=%q", a.Config.Appearance.MouseAutoCopy, string(a.Prompt.Register), a.notice)
	}
}

func TestMouseDragExcludesMarginsAndClampsWithoutScrolling(t *testing.T) {
	for _, margin := range []bool{false, true} {
		a := fixture(t)
		a.width, a.height = 90, 30
		a.Config.Clipboard = nil
		a.Session.Messages = []session.Message{{Role: "user", Content: "alpha beta"}}
		pointer := nativeRowPointer(t, a, "body", 0)
		offset := a.offset
		if margin {
			pointer.X -= 3
		}
		distance := 100
		if margin {
			distance = 1
		}
		release := mouseDrag(t, a, pointer, distance)
		screen := terminal.NewScreen(a.width, a.height, 0)
		screen.Feed([]byte(strings.ReplaceAll(a.View(), "\n", "\r\n")))
		if margin && screen.Cells[pointer.Y][2].Style.BG == color(a.Config.Palette().Second, true) {
			t.Fatal("margin-only drag highlighted a content character")
		}
		a.Update(release)
		want := "lpha beta"
		if margin {
			want = ""
		}
		if string(a.Prompt.Register) != want || a.popup != nil || a.offset != offset {
			t.Fatalf("margin/clamped drag changed wrong source: %q", string(a.Prompt.Register))
		}
	}
}

func TestMouseSelectionKeepsSourceAndCoverHistory(t *testing.T) {
	for _, change := range []string{"unrelated", "reflow", "final", "remove cover"} {
		t.Run(change, func(t *testing.T) {
			a := pluginFixture(t, "")
			a.width, a.height, a.busy = 90, 30, true
			a.Config.Clipboard = nil
			a.Session.Messages = []session.Message{{Role: "user", Content: "previous"}}
			a.partial = session.Message{Role: "assistant", Content: "*stable text with more content here"}
			draftsCommands(a).startDrafts(nil)
			var cover string
			if change == "remove cover" {
				buffer := surfaceFixture(t, a, false)
				handle := surfaceWindowFixture(t, a, buffer.ID, false)
				window := a.windows[handle].surface.window
				window.Kind, window.Area, window.Column, window.Width, window.Height = "float", "screen", 20, 15, 12
				if err := a.applySurfaceMutation(a.plugins, plugin.SurfaceMutation{Operation: "window.configure", ID: window.ID, Owner: window.Owner, Lease: a.plugins.Surfaces().OwnerLease(window.Owner), Expected: window.Revision, Window: &window}); err != nil {
					t.Fatal(err)
				}
				cover = window.ID
			}
			pointer := nativeRowPointer(t, a, "body", 1)
			a.Update(pointer)
			if a.mousePress == nil || a.mousePress.selection == nil {
				t.Fatal("source not captured before history change")
			}
			switch change {
			case "unrelated":
				a.Session.Messages[0].Content = "unrelated"
				a.Update(nil)
			case "reflow":
				a.Update(streamMsg{Chunk: ollama.Response{Message: session.Message{Content: "*"}}})
			case "final":
				a.Update(streamMsg{Final: true, Chunk: ollama.Response{Done: true, Message: a.partial}})
			case "remove cover":
				if err := a.closeSurfaceWindow(cover); err != nil {
					t.Fatal(err)
				}
				a.Update(nil)
			}
			pointer.Action, pointer.X = tea.MouseActionMotion, pointer.X+2
			if change == "remove cover" {
				pointer.X = 25
			}
			a.Update(pointer)
			a.View()
			pointer.Action = tea.MouseActionRelease
			a.Update(pointer)
			want := ""
			if change == "unrelated" {
				want = "sta"
			}
			if string(a.Prompt.Register) != want || a.popup != nil || a.inspection != nil {
				t.Fatalf("source or cover history lost: %q", string(a.Prompt.Register))
			}
		})
	}
}

func TestMouseOversizedCopyKeepsStationaryAction(t *testing.T) {
	a := fixture(t)
	a.width, a.height = 90, 30
	a.Config.Clipboard = nil
	a.Session.Messages = []session.Message{{Role: "user", Content: "short", Shown: strings.Repeat("x", mouseCopyBytes+1)}}
	pointer := nativeRowPointer(t, a, "body", 0)
	a.Update(pointer)
	if a.mousePress == nil || !a.mousePress.action || a.mousePress.selection != nil {
		t.Fatal("oversized source did not preserve only stationary action")
	}
	motion := pointer
	motion.Action, motion.X = tea.MouseActionMotion, pointer.X+1
	a.Update(motion)
	motion.Action = tea.MouseActionRelease
	a.Update(motion)
	if a.popup != nil || len(a.Prompt.Register) != 0 || !strings.Contains(a.notice, "selection unavailable") {
		t.Fatal("refused drag acted or failed to explain capture limit")
	}
	pointer = nativeRowPointer(t, a, "body", 0)
	a.Update(pointer)
	pointer.Action = tea.MouseActionRelease
	a.Update(pointer)
	if a.popup == nil || a.popup.Kind != "fork" {
		t.Fatal("oversized copy source disabled stationary row action")
	}
}
