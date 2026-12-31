package main

import (
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/charmbracelet/x/ansi"
	"github.com/erdajt/wraith/internal/config"
	"github.com/erdajt/wraith/internal/config/configtest"
	"github.com/erdajt/wraith/internal/session"
	"github.com/erdajt/wraith/internal/store"
	"github.com/erdajt/wraith/internal/terminal"
)

func TestTUIHelperProcess(t *testing.T) {
	root := os.Getenv("WRAITH_TEST_WORKSPACE")
	if root == "" {
		t.Skip("subprocess entry point")
	}

	args := []string{"--config-dir", root + "/config", "--data-dir", root + "/data", "--cache-dir", root + "/cache"}
	if index := slices.Index(os.Args, "--"); index >= 0 {
		args = append(args, os.Args[index+1:]...)
	}
	err := run(args, os.Stdout)
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}

	fmt.Fprintln(os.Stdout, "wraith-test-complete")
	os.Exit(0)
}

func TestInteractiveEditorAndPersistentShells(t *testing.T) {
	root := t.TempDir()
	t.Setenv("WRAITH_TEST_WORKSPACE", root)
	t.Setenv("TERM", "xterm-256color")
	edit := filepath.Join(root, "edit.sh")
	captured := filepath.Join(root, "captured-prompt")
	if err := os.WriteFile(edit, []byte("if [ ! -e \"$1\" ]; then\ncat \"$2\" > \"$1\"\nexit 0\nfi\nprintf ' edited' >> \"$2\"\n"), 0600); err != nil {
		t.Fatal(err)
	}

	c := configtest.Themed()
	c.AutoStart = false
	c.Appearance.PromptMaxLines = 2
	c.Host = "http://127.0.0.1:1"
	c.Shell = []string{"/bin/sh", "-i"}
	c.Editor = []string{"/bin/sh", edit, captured}

	if err := config.Save(root+"/config/config.json", c); err != nil {
		t.Fatal(err)
	}
	chat := session.New(c.Model)
	chat.Named, chat.Title = true, "terminal fixture"
	var err error
	chat.Directory, err = os.Getwd()
	if err != nil {
		t.Fatal(err)
	}
	var transcript strings.Builder
	for n := 1; n <= 60; n++ {
		fmt.Fprintf(&transcript, "row %02d\n", n)
	}
	chat.Messages = []session.Message{{Role: "assistant", Content: transcript.String()}}
	if err := (store.Store{Root: root + "/data"}).Save(chat); err != nil {
		t.Fatal(err)
	}

	bindings, err := os.ReadFile("../../docs/examples/lua/windows.lua")
	if err != nil {
		t.Fatal(err)
	}
	bindings = append(bindings, []byte(`
wraith.keymap.set("prompt.insert", "jk", {keys="<Esc>"})
`)...)
	if err := os.WriteFile(root+"/config/init.lua", bindings, 0600); err != nil {
		t.Fatal(err)
	}

	p, err := terminal.Start([]string{os.Args[0], "-test.run=^TestTUIHelperProcess$", "--", "--session", chat.ID}, "", 100, 30)
	if err != nil {
		t.Fatal(err)
	}
	defer p.Close()

	screen := terminal.NewScreen(100, 30, 100)
	waitScreen := func(want string, ready func(string) bool) {
		t.Helper()
		deadline := time.After(20 * time.Second)
		for {
			visible := ansi.Strip(strings.Join(screen.Lines(false, "", ""), "\n"))
			if ready(visible) {
				return
			}
			select {
			case event, ok := <-p.Events:
				if !ok || event.Err != nil {
					t.Fatalf("tui exited before %q: %v", want, event.Err)
				}

				if reply := screen.Feed(event.Data); len(reply) > 0 {
					if err := p.Write(reply); err != nil {
						t.Fatal(err)
					}
				}

			case <-deadline:
				t.Fatalf("timed out waiting for %q:\n%s", want, ansi.Strip(strings.Join(screen.Lines(false, "", ""), "\n")))
			}
		}
	}
	waitFor := func(want string, absent ...string) {
		t.Helper()
		waitScreen(want, func(visible string) bool {
			return strings.Contains(visible, want) && !slices.ContainsFunc(absent, func(text string) bool { return strings.Contains(visible, text) })
		})
	}
	accent, err := strconv.ParseUint(strings.TrimPrefix(c.Palette().Accent, "#"), 16, 32)
	if err != nil {
		t.Fatal(err)
	}
	cursorBG := fmt.Sprintf("48;2;%d;%d;%d", accent>>16, accent>>8&255, accent&255)
	cursor := func(x, y, oldX, oldY int) {
		t.Helper()
		waitScreen(fmt.Sprintf("cursor at %d,%d", x, y), func(string) bool {
			cell := screen.Cells[y][x]
			glyph := cell.Text == "⠳" || cell.Text == "\U0010eeee\u0305\u0305"
			if y == 27 {
				glyph = cell.Text == " "
			}
			return glyph && cell.Style.BG == cursorBG && screen.Cells[oldY][oldX].Style.BG != cursorBG
		})
	}
	dividers := func(x, y int) {
		t.Helper()
		waitScreen(fmt.Sprintf("dividers at %d,%d", x, y), func(string) bool {
			return screen.Cells[1][x].Text == "│" && (y < 0 || screen.Cells[y][x+1].Text == "─")
		})
	}
	send := func(s string) {
		t.Helper()

		if err := p.Write([]byte(s)); err != nil {
			t.Fatal(err)
		}
	}
	waitFor("W R A I T H")
	waitFor("row 60")
	send("abx")
	waitFor(" abx")
	send("\x7f")
	waitFor(" ab", " abx")
	send("界é")
	waitFor(" ab界é")
	send("\rnext line")
	waitScreen("typed newline grows prompt", func(string) bool {
		lines := screen.Lines(false, "", "")
		return strings.HasPrefix(ansi.Strip(lines[26]), " ab界é") && strings.HasPrefix(ansi.Strip(lines[27]), " next line")
	})

	send("\x1b")
	waitFor("NORMAL")
	send("ggdGddi" + strings.Repeat("x", 98))
	waitScreen("typed text wraps inside frame", func(string) bool {
		lines := screen.Lines(false, "", "")
		return ansi.Strip(lines[26]) == " "+strings.Repeat("x", 98)+" " && screen.Cells[27][1].Style.BG == cursorBG
	})
	waitFor("INSERT")
	send("\x1b")
	waitFor("NORMAL")
	send("ggdGddi")
	draft := "界 one\nline two\nline three\nline four\nline five"
	send("\x1b[200~" + draft + "\x1b[201~")
	waitFor("line five")
	bottom := func(first, last string, row int, count string) {
		t.Helper()
		waitScreen("bottom prompt: "+first+" / "+last, func(string) bool {
			lines := screen.Lines(false, "", "")
			width, height := len(screen.Cells[0]), len(screen.Cells)
			return strings.HasPrefix(ansi.Strip(lines[row]), " "+first) && strings.HasPrefix(ansi.Strip(lines[row+1]), " "+last) && strings.Contains(ansi.Strip(lines[row]+lines[row+1]), count) &&
				ansi.Strip(lines[row-1]) == strings.Repeat("─", width) &&
				ansi.Strip(lines[height-2]) == strings.Repeat("─", width) && strings.Contains(ansi.Strip(lines[height-1]), "INSERT")
		})
	}
	bottom("line four", "line five", 26, "↑3")
	send("\x1b[<0;99;27M\x1b[<0;99;27m")
	waitFor("界 one", "line five")
	bottom("界 one", "line two", 26, "↓3")
	if err := p.Resize(50, 18); err != nil {
		t.Fatal(err)
	}
	screen.Resize(50, 18)
	bottom("界 one", "line two", 14, "↓3")
	send("\x1b[<0;49;16M\x1b[<0;49;16m")
	waitFor("line five", "界 one")
	bottom("line four", "line five", 14, "↑3")
	if err := p.Resize(100, 30); err != nil {
		t.Fatal(err)
	}
	screen.Resize(100, 30)
	bottom("line four", "line five", 26, "↑3")
	send("\x05")
	waitFor("editor closed without saving")
	content, err := os.ReadFile(captured)
	if err != nil || string(content) != draft {
		t.Fatalf("editor received changed draft: %q %v", content, err)
	}
	send("\x1b")
	waitFor("NORMAL")
	send("ggdGdd")
	waitScreen("empty prompt", func(string) bool { return strings.Trim(ansi.Strip(screen.Lines(false, "", "")[27]), " ") == "" })
	send("\x0bgg")
	cursor(2, 1, 1, 27)
	send("\x17\x16")
	cursor(52, 1, 2, 1)
	dividers(49, -1)
	send("\x08")
	cursor(2, 1, 52, 1)
	send("\x0c\x17s")
	cursor(52, 14, 2, 1)
	dividers(49, 13)
	send("\x0b")
	cursor(52, 1, 52, 14)
	send("\x0a")
	cursor(52, 14, 52, 1)
	send("\x0a")
	cursor(1, 27, 52, 14)
	send("\x0b")
	cursor(52, 14, 1, 27)
	send("\x17>")
	cursor(47, 14, 52, 14)
	dividers(44, 13)
	send("\x17+")
	cursor(47, 12, 47, 14)
	dividers(44, 11)
	if err := p.Resize(48, 16); err != nil {
		t.Fatal(err)
	}
	screen.Resize(48, 16)
	waitFor("wraith needs a terminal")
	if err := p.Resize(100, 30); err != nil {
		t.Fatal(err)
	}
	screen.Resize(100, 30)
	cursor(47, 12, 47, 14)
	dividers(44, 11)
	send("\x17=")
	cursor(52, 14, 47, 12)
	dividers(49, 13)
	send("\x17o\ti")
	send("draft with spacesjk")
	waitFor("NORMAL")
	send("\x05")
	waitFor("connection refused")
	send("kept draft")
	waitFor("kept draft")
	send("\x1be")
	waitFor("scratch shell")
	send("WRAITH_TEST_STATE=yes; printf '\\n%s:%s\\n' retained \"$WRAITH_TEST_STATE\"\r")
	waitFor("retained:yes")
	send("\x1be")
	waitFor("kept draft", "scratch shell")
	send("\x1be")
	waitFor("scratch shell")
	send("printf '\\n%s:%s\\n' survived \"$WRAITH_TEST_STATE\"\r")
	waitFor("survived:yes")
	send("\x1be\x1bs")
	waitFor("side shell")
	send("printf '\\n%s:%s\\n' independent \"${WRAITH_TEST_STATE-unset}\"\r")
	waitFor("independent:unset")
	send("\x11")
	waitFor("unsent draft")
	send("\x1bs")
	waitFor("kept draft", "side shell")
	send("\x1b")
	waitFor("NORMAL")
	send(":qa!\r")
	deadline := time.After(20 * time.Second)
	for {
		select {
		case _, ok := <-p.Events:
			if !ok {
				return
			}
		case <-deadline:
			t.Fatal("tui did not exit")
		}
	}
}
