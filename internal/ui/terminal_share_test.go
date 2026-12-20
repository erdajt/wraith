package ui

import (
	"strings"
	"testing"

	"github.com/erdajt/wraith/internal/contextual"
	"github.com/erdajt/wraith/internal/terminal"
)

func TestTerminalEvidenceRequiresSharingAndDeduplicatesSnapshots(t *testing.T) {
	a := fixture(t)
	a.loading = true
	s := terminal.NewScreen(40, 4, 50)
	s.Feed([]byte("private terminal output"))
	id, p := shellFixture(a, "scratch", s)
	p.Read = terminalText(s)
	s.Feed([]byte(" written after it was read"))

	if len(a.Session.Messages) != 0 {
		t.Fatal("reading shared terminal output")
	}

	a.shareTerminal(id, "")
	if strings.Contains(a.Session.Messages[0].Content, "written after") {
		t.Fatal("the share was not the text the extension read")
	}
	p.Read = ""

	if len(a.Session.Messages) != 1 || !strings.Contains(a.Session.Messages[0].Content, "private terminal output") {
		t.Fatal("share lost terminal evidence")
	}

	if err := a.syncTerminalEvidence(); err != nil {
		t.Fatal(err)
	}

	if len(a.Session.Messages) != 2 {
		t.Fatal("a snapshot with new output was not shared once")
	}
	if err := a.syncTerminalEvidence(); err != nil || len(a.Session.Messages) != 2 {
		t.Fatal("unchanged terminal snapshot duplicated")
	}

	s.Feed([]byte(" changed"))

	if err := a.syncTerminalEvidence(); err != nil {
		t.Fatal(err)
	}

	if len(a.Session.Messages) != 3 {
		t.Fatal("changed snapshot was not shared")
	}
}

func TestAutomaticTerminalEvidenceOffersCompactionBeforeRequest(t *testing.T) {
	a := fixture(t)
	a.Config.Execution.AutoShare = "on"
	a.Prompt.Set("inspect the terminal")
	a.Config.Context = contextual.ChatUsed(a.Session, a.Config, a.Instructions) + a.Config.ReplyLimit + 180
	s := terminal.NewScreen(80, 10, 100)
	s.Feed([]byte(strings.Repeat("evidence ", 200)))
	shellFixture(a, "scratch", s)
	a.focus = "prompt"
	a.submit()
	admitted(t, a, a.conversation)

	if a.busy || a.popup == nil || a.popup.Kind != "overflow" || !a.pendingAgent {
		t.Fatal("shared terminal evidence bypassed overflow handling")
	}

	if len(a.Session.Messages) != 2 || !strings.Contains(a.Session.Messages[1].Content, `terminal "scratch" snapshot`) {
		t.Fatal("prompt or terminal evidence was lost")
	}
}

func TestTerminalEvidenceRedactsBeforeExcerptCutsPrivateValue(t *testing.T) {
	a := fixture(t)
	a.environmentCommand("set TARGET=private.example", false)
	a.Config.Execution.OutputContext = 256
	evidence := a.terminalEvidence("scratch", strings.Repeat("x", 250)+"private.example")
	if strings.Contains(evidence.Content, "private") {
		t.Fatal("excerpt exposed a private value prefix")
	}
}
