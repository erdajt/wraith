package ui

import (
	"net/http"
	"strings"
	"testing"

	"github.com/charmbracelet/x/ansi"
	"github.com/erdajt/wraith/internal/ollama"
)

func TestFirstPromptFadesWithoutObscuringOrDelayingTheConversation(t *testing.T) {
	a := fixture(t)
	a.width, a.height, a.frame = 80, 29, 54
	a.Client.HTTP.Transport = transport(func(r *http.Request) (*http.Response, error) { <-r.Context().Done(); return nil, r.Context().Err() })
	a.Prompt.Set("Summarize README.md.")
	a.submit()
	if !a.busy {
		t.Fatal("request did not start", a.notice)
	}
	defer a.cancel()

	a.receive(streamMsg{Serial: a.streamSerial, Chunk: ollama.Response{Thinks: true}})
	p := a.Config.Palette()
	for step := range fadeFrames {
		actual, ok := a.hoodFade()
		view := ansi.Strip(a.View())
		if !ok || actual != step || !strings.Contains(view, "Summarize README.md.") || !strings.Contains(view, "thinking") {
			t.Fatal("handoff lost the prompt or stream state", step)
		}
		if step == 0 && !strings.Contains(view, "█") {
			t.Fatal("handoff lost the hood")
		}
		a.frame++
	}
	if _, ok := a.hoodFade(); ok || !strings.HasPrefix(a.workspaceNotice(p, false), a.watchMark(p)) {
		t.Fatal("eye did not land in the activity line")
	}
	rows := []string{"occupied"}
	if a.drawHoodFade(rows, 80, len(rows), 0, p) || rows[0] != "occupied" {
		t.Fatal("handoff took space from a full transcript")
	}
	a.frame--
	a.Config.Animations = false
	if _, ok := a.hoodFade(); ok {
		t.Fatal("reduced motion kept the handoff active")
	}
	a.Config.Animations = true
	a.streamStopped = true
	if _, ok := a.hoodFade(); ok {
		t.Fatal("cancelled request kept the handoff active")
	}
}
