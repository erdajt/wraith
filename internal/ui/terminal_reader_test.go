package ui

import (
	"context"
	"strings"
	"testing"
	"unicode/utf8"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/erdajt/wraith/internal/terminal"
)

// TestAWrappedLineIsSharedAsOne hides a private value that the terminal broke over two rows, also after it scrolled
// away and after the terminal was made wider.
func TestAWrappedLineIsSharedAsOne(t *testing.T) {
	a := fixture(t)
	a.environmentCommand("set TARGET=long.private.example", false)
	s := terminal.NewScreen(20, 3, 50)
	s.Feed([]byte("connect long.private.example:22\r\nnext\r\nexactly twenty chars\r\nx漢字漢字漢字漢字漢字\r\nnow long.private.example"))
	s.Resize(30, 3)
	want := "connect wraith::TARGET:22\nnext\nexactly twenty chars\nx漢字漢字漢字漢字漢字\nnow wraith::TARGET"
	_, p := shellFixture(a, "scratch", s)
	if got, _, err := a.sharedShell(p); err != nil || got != want {
		t.Fatalf("got %q, %v", got, err)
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

// TestTheNewestLinesFitABuffer cuts a long line into pieces for a buffer, never inside a character.
func TestTheNewestLinesFitABuffer(t *testing.T) {
	long := strings.Repeat("é", bufferLine)
	for name, c := range map[string]struct {
		text      string
		limit     int
		pieces    int
		truncated bool
	}{
		"short":          {"a\n\nb", 100, 3, false},
		"older left out": {"older\nnewer", 10, 1, true},
		"long line":      {"a\n" + long + "\nb", 4 * bufferLine, 4, false},
		"quotes":         {strings.Repeat(`"`, 60), 100, 0, true},
		"only its end":   {"a\n" + long, bufferLine + 100, 1, true},
	} {
		shown, truncated := newestLines(c.text, c.limit)
		if len(shown) != c.pieces || truncated != c.truncated {
			t.Errorf("%s: %d pieces, truncated %t", name, len(shown), truncated)
		}
		for _, line := range shown {
			if len(line) > bufferLine || !utf8.ValidString(line) {
				t.Errorf("%s: a line of %d bytes", name, len(line))
			}
		}
	}
}

// TestWhatTheAssistantMayReadOfAShell hides a private value before the text is cut in the middle of it.
func TestWhatTheAssistantMayReadOfAShell(t *testing.T) {
	a := pluginFixture(t, `
wraith.commands.create("peek", function(ctx)
	wraith.terminals.text({ buffer = ctx.argument, shared = true }, function(got)
		assert(got.data.ok and not got.data.result.lines, "no text")
		local text = got.data.result.text
		wraith.notify(#text .. " " .. tostring(got.data.result.truncated) .. " " .. tostring(text:find(".example", 1, true)) .. " " .. text:sub(-22))
	end)
end, "read a shell", { arguments = true })`)
	a.environmentCommand("set TARGET=private.example", false)
	a.popup = nil
	id, p := storeShell(t, a, "scratch")
	p.Screen = terminal.NewScreen(80, 10, 5000)
	p.Screen.Feed([]byte(strings.Repeat("private.example ", 17000) + "\r\nat wraith's end"))
	runWorkspace(t, a, a.runCommand("peek "+id), func(ctx context.Context, loop func(func() tea.Cmd)) error {
		return settled(ctx, loop, func() bool {
			return strings.Contains(a.notice, " true nil ") && strings.Contains(a.notice, "ARGET") && strings.HasSuffix(a.notice, "at wraith's end")
		})
	})
}
