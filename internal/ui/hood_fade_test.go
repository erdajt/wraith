package ui

import (
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/charmbracelet/x/ansi"
	"github.com/erdajt/wraith/internal/ollama"
)

func firstHoodPrompt(t *testing.T, prompt string, frame int) (*App, hoodOrigin, []string) {
	t.Helper()
	a := fixture(t)
	a.width, a.height, a.frame = 80, 29, frame
	a.Client.HTTP.Transport = transport(func(r *http.Request) (*http.Response, error) { <-r.Context().Done(); return nil, r.Context().Err() })
	a.Prompt.Set(prompt)
	before := strings.Split(ansi.Strip(a.View()), "\n")
	origin := a.lastHood
	a.submit()
	if !a.busy {
		t.Fatal("request did not start", a.notice)
	}
	t.Cleanup(a.cancel)
	a.receive(streamMsg{Serial: a.streamSerial, Chunk: ollama.Response{Thinks: true}})
	return a, origin, before
}

func TestFirstPromptCarriesTheVisibleHoodThroughOneBlink(t *testing.T) {
	t.Setenv("WRAITH_IMAGES", "0")
	for _, initial := range []int{4, 24, 54} {
		a, origin, before := firstHoodPrompt(t, "Summarize README.md.", initial)
		m := a.handoff
		if m == nil || m.hoodOrigin != origin {
			t.Fatal("handoff lost the last visible pose")
		}
		for step := 0; step < blinkAt+len(watchLanding); step++ {
			if step > 0 {
				a.Update(hoodTick{m, m.start.Add(time.Duration(step) * hoodInterval)})
			}
			view := strings.Split(ansi.Strip(a.View()), "\n")
			notice := view[a.geometry().noticeRow]
			if !strings.Contains(strings.Join(view, "\n"), "Summarize README.md.") || !strings.Contains(notice, "thinking") {
				t.Fatal("handoff covered the conversation", step)
			}
			bodyOwnsEye := strings.HasPrefix(notice, "      thinking")
			if bodyOwnsEye != (step < blinkAt) {
				t.Fatalf("wrong eye at step %d: %q", step, notice)
			}
			if step == 0 {
				top := a.geometry().body.y + origin.y
				for y := top; y < top+origin.columns*hoodHeight/hoodWidth/2; y++ {
					prior := []rune(before[y])
					now := []rune(view[y])
					for x := origin.x; x < origin.x+origin.columns; x++ {
						if strings.ContainsRune("█▀▄", prior[x]) && now[x] != prior[x] {
							t.Fatalf("submit clipped the hood at %d,%d", x, y)
						}
					}
				}
			}
			if step == blinkAt && !strings.Contains(notice, watchText[watchLanding[0]]) {
				t.Fatal("eye reopened before landing")
			}
		}
		a.frame += 11
		a.Update(hoodTick{m, m.start.Add(2 * time.Second)})
		if a.handoff != nil || a.watchFrame() != 0 {
			t.Fatal("landed eye should start its normal loop at rest")
		}
	}
}

func TestHandoffYieldsToTextAndInterruptedRequests(t *testing.T) {
	a, _, _ := firstHoodPrompt(t, strings.Repeat("keep ", 13), 30)
	view := ansi.Strip(a.View())
	if a.handoff != nil || !strings.Contains(view, strings.TrimSpace(strings.Repeat("keep ", 13))) || !strings.Contains(view, "thinking") {
		t.Fatal("occupied transcript did not keep its text and activity line")
	}

	for _, mode := range []string{"reply", "cancel", "reduced motion"} {
		a, _, _ := firstHoodPrompt(t, "hello", 32)
		m := a.handoff
		switch mode {
		case "reply":
			a.partial.Content = "done"
		case "cancel":
			a.streamStopped = true
		case "reduced motion":
			a.Config.Animations = false
		}
		if a.advanceHood(hoodTick{m, m.start.Add(hoodInterval)}) != nil || a.handoff != nil {
			t.Fatal("handoff outlived", mode)
		}
	}
}
