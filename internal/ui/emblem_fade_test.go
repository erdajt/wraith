package ui

import (
	"net/http"
	"strings"
	"testing"
	"time"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/x/ansi"
	"github.com/erdajt/wraith/internal/ollama"
	"github.com/erdajt/wraith/internal/plugin"
	"github.com/erdajt/wraith/internal/terminal"
)

func firstEmblemPrompt(t *testing.T, prompt string, frame, height int) (*App, emblemOrigin, []string) {
	t.Helper()
	a := fixture(t)
	a.width, a.height, a.frame = 80, height, frame
	a.Client.HTTP.Transport = transport(func(r *http.Request) (*http.Response, error) { <-r.Context().Done(); return nil, r.Context().Err() })
	a.Prompt.Set(prompt)
	a.View()
	prepared := a.submit()()
	before := strings.Split(ansi.Strip(a.View()), "\n")
	origin := a.lastEmblem
	a.Update(prepared)
	if !a.busy {
		t.Fatal("request did not start", a.notice)
	}
	t.Cleanup(a.cancel)
	a.receive(streamMsg{Serial: a.streamSerial, Chunk: ollama.Response{Thinks: true}})
	return a, origin, before
}

func TestFirstPromptFadesTheVisibleEmblem(t *testing.T) {
	t.Setenv("WRAITH_IMAGES", "0")
	for _, initial := range []int{4, 24, 54} {
		a, origin, before := firstEmblemPrompt(t, "Summarize README.md.", initial, 35)
		m := a.handoff
		if m == nil || m.emblemOrigin != origin {
			t.Fatalf("handoff lost last visible pose: motion=%+v origin=%+v phase=%s", m, origin, a.phase)
		}
		var userRow mouseRowHit
		var first *terminal.Screen
		for step := 0; step < emblemFadeFrames; step++ {
			if step > 0 {
				a.Update(emblemTick{m, m.start.Add(time.Duration(step) * emblemInterval)})
			}
			frame := a.View()
			view := strings.Split(ansi.Strip(frame), "\n")
			notice := view[a.geometry().noticeRow]
			if !strings.Contains(strings.Join(view, "\n"), "Summarize README.md.") || !strings.Contains(notice, "thinking") {
				t.Fatal("handoff covered the conversation", step)
			}
			if !strings.HasPrefix(notice, "      thinking") {
				t.Fatalf("wrong mark at step %d: %q", step, notice)
			}

			if step == 0 || step == emblemFadeFrames/2 || step == emblemFadeFrames-1 {
				screen := terminal.NewScreen(a.width, a.height, 0)
				screen.Feed([]byte(strings.ReplaceAll(frame, "\n", "\r\n")))
				if step == 0 {
					first = screen
				} else {
					changed := false
					for y := origin.y; y < origin.y+origin.columns*emblemHeight/emblemWidth/2; y++ {
						for x := origin.x; x < origin.x+origin.columns; x++ {
							before, after := first.Cells[y][x], screen.Cells[y][x]
							if !strings.ContainsAny(before.Text, "█▀▄") {
								continue
							}
							if step == emblemFadeFrames-1 {
								if after.Text != " " {
									t.Fatal("completed fade retained an artwork cell", x, y)
								}
							} else if before.Text != after.Text {
								t.Fatal("fade changed the captured pose", x, y)
							}
							changed = changed || before.Style.FG != after.Style.FG
						}
					}
					if !changed {
						t.Fatal("fade did not change the painted colors")
					}
				}
			}

			found := false
			for _, pane := range a.mouseFrame {
				for _, row := range pane.rows {
					if row.source.message != 0 || row.source.section != "body" {
						continue
					}
					found = true
					if row.user != workspaceMessageID(a.Session, 0) || row.copy == ([32]byte{}) || step > 0 && row != userRow {
						t.Fatal("animation changed the user row's mouse identity")
					}
					userRow = row
				}
			}
			if !found {
				t.Fatal("animation lost the copyable user row")
			}
			if step == 0 {
				top, strokes := origin.y, 0
				for y := top; y < top+origin.columns*emblemHeight/emblemWidth/2; y++ {
					prior := []rune(before[y])
					now := []rune(view[y])
					for x := origin.x; x < origin.x+origin.columns; x++ {
						if strings.ContainsRune("█▀▄", prior[x]) {
							strokes++
							if now[x] != prior[x] {
								t.Fatalf("submit clipped the emblem at %d,%d", x, y)
							}
						}
					}
				}
				if strokes == 0 {
					t.Fatal("no visible emblem strokes were compared")
				}
			}
		}
		a.frame += 11
		a.Update(emblemTick{m, m.start.Add(2 * time.Second)})
		if a.handoff != nil || a.workingFrame(true) != 0 {
			t.Fatal("faded emblem should start its normal loop at rest")
		}
		notice, _, _ := a.workspaceNotice(a.Config.Palette(), false)
		if !strings.Contains(ansi.Strip(notice), workingText[0]+" thinking") {
			t.Fatal("completed fade did not reveal the activity mark")
		}
	}
}

func TestHandoffYieldsToTextAndInterruptedRequests(t *testing.T) {
	a, _, _ := firstEmblemPrompt(t, strings.Repeat("keep ", 13), 30, 29)
	view := ansi.Strip(a.View())
	if a.handoff != nil || !strings.Contains(view, strings.TrimSpace(strings.Repeat("keep ", 13))) || !strings.Contains(view, "thinking") {
		t.Fatal("occupied transcript did not keep its text and activity line")
	}

	a, _, _ = firstEmblemPrompt(t, "hello", 32, 29)
	if a.handoff == nil {
		t.Fatal("heading collision fixture did not arm its handoff")
	}
	view = ansi.Strip(a.View())
	if a.handoff != nil || !strings.Contains(view, "WRAITH  02 · thinking") {
		t.Fatal("new heading phase did not take precedence over colliding artwork")
	}

	for _, mode := range []string{"reply", "cancel", "reduced motion"} {
		a, _, _ := firstEmblemPrompt(t, "hello", 32, 29)
		m := a.handoff
		switch mode {
		case "reply":
			a.partial.Content = "done"
		case "cancel":
			a.streamStopped = true
		case "reduced motion":
			a.Config.Animations = false
		}
		if a.advanceEmblem(emblemTick{m, m.start.Add(emblemInterval)}) != nil || a.handoff != nil {
			t.Fatal("handoff outlived", mode)
		}
	}
}

func TestHandoffWaitsForAdmissionAndPreservesNewerNotices(t *testing.T) {
	for _, notice := range []string{"", "4 characters copied"} {
		t.Run(notice, func(t *testing.T) {
			a := fixture(t)
			a.width, a.height = 80, 29
			seen := modelCalls(a, func(string) string { return "done" })
			a.Prompt.Set("hello")
			a.View()
			prepared := a.submit()()
			a.Update(tick(time.Now()))
			a.View()
			if a.handoff != nil || a.busy || len(seen) != 0 || len(a.Session.Messages) != 0 {
				t.Fatal("pending preparation started the request or handoff")
			}

			if notice != "" {
				if err := a.Store.Save(a.Session); err != nil {
					t.Fatal(err)
				}
				restore := blockDraftSave(t, a, a.Session.ID)
				a.Update(prepared)
				if a.handoff != nil || a.busy || len(seen) != 0 || a.admission == nil || !a.admission.failed {
					t.Fatal("failed save started the request or handoff")
				}
				restore()
				a.runCommand("retry")
				prepared = a.listen()()
				a.notice = notice
			}
			a.View()
			a.Update(prepared)
			if !a.busy || a.handoff == nil || a.notice != notice {
				t.Fatalf("admitted handoff lost notice ownership: busy=%v handoff=%v notice=%q", a.busy, a.handoff, a.notice)
			}
			saved, err := a.Store.Load(a.Session.ID)
			if err != nil || len(saved.Messages) != 1 || saved.Messages[0].Content != "hello" {
				t.Fatal("handoff preceded accepted prompt persistence", err)
			}

			drain(t, a)
			a.Prompt.Set("next turn")
			a.View()
			a.submit()
			a.View()
			admitted(t, a, a.conversation)
			if !a.busy || a.handoff != nil {
				t.Fatal("later prompt replayed the welcome handoff")
			}
			drain(t, a)
		})
	}
}

func TestHandoffCannotReturnAfterCancelOrWindowChange(t *testing.T) {
	for _, action := range []string{"cancel", "window", "completion", "prompt growth"} {
		t.Run(action, func(t *testing.T) {
			a, _, _ := firstEmblemPrompt(t, "hello", 32, 29)
			motion, window := a.handoff, a.windowID
			if motion == nil {
				t.Fatal("missing initial handoff")
			}
			switch action {
			case "cancel":
				a.Update(tea.KeyMsg{Type: tea.KeyCtrlC})
			case "completion":
				a.Update(key("/"))
				if _, _, visible := a.completions(); !visible {
					t.Fatal("completion did not open")
				}
				a.Update(tea.KeyMsg{Type: tea.KeyBackspace})
			case "prompt growth":
				a.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune("one\ntwo"), Paste: true})
				if a.geometry().promptText.height != 2 {
					t.Fatal("prompt did not grow")
				}
				a.Prompt.Set("")
				a.Update(tick(time.Now()))
			case "window":
				a.focus = "chat"
				a.Update(tea.KeyMsg{Type: tea.KeyCtrlW})
				a.Update(key("v"))
				if a.windowID == window {
					t.Fatal("split did not change focused window")
				}
				a.Update(tea.KeyMsg{Type: tea.KeyCtrlW})
				a.Update(key("h"))
				if a.windowID != window {
					t.Fatal("did not return to original window")
				}
			}
			a.Update(emblemTick{motion, motion.start.Add(emblemInterval)})
			a.View()
			if a.handoff != nil {
				t.Fatal("stale tick revived interrupted handoff")
			}
		})
	}
}

func TestCustomWelcomeRevokesRenderedNativeOrigin(t *testing.T) {
	a := pluginFixture(t, "")
	a.width, a.height = 80, 29
	modelCalls(a, func(string) string { return "done" })
	a.Prompt.Set("hello")
	prepared := a.submit()()
	a.View()
	if a.lastEmblem.owner == nil {
		t.Fatal("native welcome was not visible")
	}
	a.Update(key("/"))
	a.View()
	if a.lastEmblem.owner != nil {
		t.Fatal("completion retained a covered native origin")
	}
	a.Update(tea.KeyMsg{Type: tea.KeyBackspace})
	a.View()
	if a.lastEmblem.owner == nil {
		t.Fatal("uncovered welcome did not render again")
	}
	regionFixture(t, a, "config", plugin.SurfaceRegion{Slot: "welcome", Lines: []string{"custom workspace"}})
	a.Update(prepared)
	if !a.busy || a.handoff != nil {
		t.Fatal("new welcome owner inherited the old native animation")
	}
	drain(t, a)
}
