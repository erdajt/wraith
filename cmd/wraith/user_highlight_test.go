package main

import (
	"os"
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

func TestInteractiveUserHighlightToggle(t *testing.T) {
	root := t.TempDir()
	t.Setenv("WRAITH_TEST_WORKSPACE", root)
	t.Setenv("TERM", "xterm-256color")
	c := configtest.Themed()
	c.AutoStart, c.Animations = false, false
	c.Host = "http://127.0.0.1:1"
	custom := c.Palette()
	custom.BG, custom.Border, custom.UserBG = "#102030", "#304050", ""
	c.Themes, c.Theme = map[string]config.Palette{"custom": custom}, "custom"
	if err := config.Save(root+"/config/config.yaml", c); err != nil {
		t.Fatal(err)
	}
	chat := session.New(c.Model)
	chat.Named, chat.Title = true, "highlight fixture"
	chat.Messages = []session.Message{{Role: "user", Content: "hello **bold** 界é"}, {Role: "assistant", Content: "response"}}
	if err := (store.Store{Root: root + "/data"}).Save(chat); err != nil {
		t.Fatal(err)
	}
	p, err := terminal.Start([]string{os.Args[0], "-test.run=^TestTUIHelperProcess$", "--", "--session", chat.ID}, "", 80, 24)
	if err != nil {
		t.Fatal(err)
	}
	defer p.Close()
	screen := terminal.NewScreen(80, 24, 0)
	wait := func(background string, notice string) {
		t.Helper()
		deadline := time.NewTimer(20 * time.Second)
		defer deadline.Stop()
		for {
			rows := screen.Lines(false, "", "")
			plain := ansi.Strip(strings.Join(rows, "\n"))
			for y, row := range rows {
				if strings.Contains(ansi.Strip(row), "hello bold 界é") && strings.Contains(plain, notice) && strings.Contains(plain, "response") {
					if screen.Cells[y][2].Style.BG == background && screen.Cells[y][79].Style.BG == background && screen.Cells[22][79].Style.BG == "48;2;16;32;48" {
						return
					}
				}
			}
			select {
			case event, ok := <-p.Events:
				if !ok || event.Err != nil {
					t.Fatalf("TUI exited: %v", event.Err)
				}
				if reply := screen.Feed(event.Data); len(reply) > 0 {
					if err := p.Write(reply); err != nil {
						t.Fatal(err)
					}
				}
			case <-deadline.C:
				t.Fatalf("missing background %s / %s:\n%s", background, notice, plain)
			}
		}
	}
	wait("48;2;32;48;64", "")
	for _, enabled := range []string{"false", "true"} {
		if err := p.Write([]byte("/set appearance.user_highlight " + enabled + "\r")); err != nil {
			t.Fatal(err)
		}
		background := "48;2;16;32;48"
		if enabled == "true" {
			background = "48;2;32;48;64"
		}
		wait(background, "appearance.user_highlight")
	}
	if err := p.Write([]byte("\x11")); err != nil {
		t.Fatal(err)
	}
	var finished strings.Builder
	deadline := time.NewTimer(20 * time.Second)
	defer deadline.Stop()
	for {
		select {
		case event, ok := <-p.Events:
			finished.Write(event.Data)
			if !ok {
				if !strings.Contains(finished.String(), "wraith-test-complete") {
					t.Fatal("TUI exited without completing the helper")
				}
				return
			}
		case <-deadline.C:
			t.Fatal("TUI did not quit")
		}
	}
}
