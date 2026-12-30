package ui

import (
	"context"
	"strings"
	"testing"
	"unicode/utf8"

	tea "github.com/charmbracelet/bubbletea"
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

// TestAWrappedLineIsSharedAsOne hides a private value that the terminal broke over two rows, also after it scrolled
// away and after the terminal was made wider.
func TestAWrappedLineIsSharedAsOne(t *testing.T) {
	a := fixture(t)
	a.loading = true
	a.environmentCommand("set TARGET=long.private.example", false)
	s := terminal.NewScreen(20, 3, 50)
	s.Feed([]byte("connect long.private.example:22\r\nnext\r\nexactly twenty chars\r\nx漢字漢字漢字漢字漢字\r\nnow long.private.example"))
	s.Resize(30, 3)
	want := "connect wraith::TARGET:22\nnext\nexactly twenty chars\nx漢字漢字漢字漢字漢字\nnow wraith::TARGET"
	id, _ := shellFixture(a, "scratch", s)
	a.shareTerminal(id, "")
	if got := a.Session.Messages[0].Content; !strings.HasSuffix(got, "\n"+want) {
		t.Fatalf("got %q", got)
	}

	s.Feed([]byte("\x1b[2J\x1b[H" + strings.Repeat("x", 30) + "\x1b[2;1Hover\x1b[1;30Hy"))
	if got := terminalText(s); !strings.HasSuffix(got, strings.Repeat("x", 29)+"y\nover") {
		t.Fatalf("a row that was written over goes on: %q", got)
	}
}

// TestNothingIsLostBehindAnOldEdge reads what was written behind the place where a line wrapped before the terminal was
// made wider.
func TestNothingIsLostBehindAnOldEdge(t *testing.T) {
	s := terminal.NewScreen(10, 3, 0)
	s.Feed([]byte("0123456789ab"))
	s.Resize(20, 3)
	s.Feed([]byte("\x1b[1;12Hbehind"))
	if got := terminalText(s); got != "0123456789 behind\nab" {
		t.Fatalf("got %q", got)
	}
}

// TestTheNewestLinesFitABuffer cuts a long line into pieces for a buffer, never inside a character, and keeps the text
// that is shared whole.
func TestTheNewestLinesFitABuffer(t *testing.T) {
	long := strings.Repeat("é", bufferLine)
	for name, c := range map[string]struct {
		text      string
		limit     int
		pieces    int
		whole     string
		truncated bool
	}{
		"short":          {"a\n\nb", 100, 3, "a\n\nb", false},
		"older left out": {"older\nnewer", 10, 1, "newer", true},
		"long line":      {"a\n" + long + "\nb", 4 * bufferLine, 4, "a\n" + long + "\nb", false},
		"only its end":   {"a\n" + long, bufferLine + 100, 1, long, true},
	} {
		shown, whole, truncated := newestLines(c.text, c.limit)
		if len(shown) != c.pieces || whole != c.whole || truncated != c.truncated {
			t.Errorf("%s: %d pieces, %d bytes, truncated %t", name, len(shown), len(whole), truncated)
		}
		for _, line := range shown {
			if len(line) > bufferLine || !utf8.ValidString(line) {
				t.Errorf("%s: a line of %d bytes", name, len(line))
			}
		}
	}
}

func TestAutomaticTerminalEvidenceOffersCompactionBeforeRequest(t *testing.T) {
	a := fixture(t)
	a.Config.Terminal.Share = true
	a.Prompt.Set("inspect the terminal")
	a.Config.Context = a.chatUsed() + a.Config.ReplyLimit + 180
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

// TestWhatTheAssistantMayReadOfAShell hides a private value before the text is cut in the middle of it.
func TestWhatTheAssistantMayReadOfAShell(t *testing.T) {
	a := pluginFixture(t, `
wraith.commands.create("peek", function(ctx)
	wraith.terminals.text({ buffer = ctx.argument, shared = true }, function(got)
		assert(got.data.ok and not got.data.result.lines, "no text")
		local text = got.data.result.text
		wraith.notify(#text .. " " .. tostring(got.data.result.truncated) .. " " .. tostring(text:find("private", 1, true)) .. " " .. text:sub(-16))
	end)
end, "read a shell", { arguments = true })`)
	a.environmentCommand("set TARGET=private.example", false)
	a.popup = nil
	id, p := storeShell(t, a, "scratch")
	p.Screen = terminal.NewScreen(80, 10, 5000)
	p.Screen.Feed([]byte(strings.Repeat("private.example ", 17000) + "\r\nat wraith's end"))
	runWorkspace(t, a, a.runCommand("peek "+id), func(ctx context.Context, loop func(func() tea.Cmd)) error {
		return settled(ctx, loop, func() bool { return strings.Contains(a.notice, " true nil ") })
	})
}
