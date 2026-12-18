package main

import (
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/charmbracelet/x/ansi"
	"github.com/erdajt/wraith/internal/config"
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
	if err := os.WriteFile(edit, []byte("printf ' edited' >> \"$1\"\n"), 0600); err != nil {
		t.Fatal(err)
	}

	c := config.Default()
	c.AutoStart = false
	c.Appearance.PromptMaxLines = 2
	c.Host = "http://127.0.0.1:1"
	c.Shell = []string{"/bin/sh", "-i"}
	c.Editor = []string{"/bin/sh", edit}

	if err := config.Save(root+"/config/config.json", c); err != nil {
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

	p, err := terminal.Start([]string{os.Args[0], "-test.run=^TestTUIHelperProcess$"}, "", 100, 30)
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
	send := func(s string) {
		t.Helper()

		if err := p.Write([]byte(s)); err != nil {
			t.Fatal(err)
		}
	}
	waitFor("W R A I T H")
	send("\x1b[200~界 one\nline two\nline three\nline four\nline five\x1b[201~")
	waitFor("line five")
	bottom := func(first, last string, row int, count string) {
		t.Helper()
		waitScreen("bottom prompt: "+first+" / "+last, func(string) bool {
			lines := screen.Lines(false, "", "")
			return strings.HasPrefix(ansi.Strip(lines[row]), first) && strings.HasPrefix(ansi.Strip(lines[row+1]), last) && strings.Contains(ansi.Strip(lines[row]+lines[row+1]), count)
		})
	}
	bottom("line four", "line five", 28, "↑3")
	send("\x1b[<0;100;29M\x1b[<0;100;29m")
	waitFor("界 one", "line five")
	bottom("界 one", "line two", 28, "↓3")
	if err := p.Resize(50, 18); err != nil {
		t.Fatal(err)
	}
	screen.Resize(50, 18)
	bottom("界 one", "line two", 16, "↓3")
	send("\x1b[<0;50;18M\x1b[<0;50;18m")
	waitFor("line five", "界 one")
	bottom("line four", "line five", 16, "↑3")
	if err := p.Resize(100, 30); err != nil {
		t.Fatal(err)
	}
	screen.Resize(100, 30)
	bottom("line four", "line five", 28, "↑3")
	send("\x1b")
	waitFor("NORMAL")
	send("ggdGdd")
	waitScreen("empty prompt", func(string) bool { return strings.TrimSpace(ansi.Strip(screen.Lines(false, "", "")[29])) == "" })
	send("\x17\x16")
	waitFor("conversation window 2 · 2 open")
	send("\x08")
	waitFor("conversation window 1 · 2 open")
	send("\x0c\x17s")
	waitFor("conversation window 3 · 3 open")
	send("\x0b")
	waitFor("conversation window 2 · 3 open")
	send("\x0a")
	waitFor("conversation window 3 · 3 open")
	send("\x0a")
	waitFor("prompt focused")
	send("\x0b")
	waitFor("conversation window 3 · 3 open")
	send("\x17>")
	waitFor("conversation window 3 · 55×11")
	send("\x17+")
	waitFor("conversation window 3 · 55×13")
	if err := p.Resize(48, 16); err != nil {
		t.Fatal(err)
	}
	screen.Resize(48, 16)
	waitFor("wraith needs a terminal")
	if err := p.Resize(100, 30); err != nil {
		t.Fatal(err)
	}
	screen.Resize(100, 30)
	waitFor("W R A I T H")
	send("\x17=")
	waitFor("conversation window 3 · 50×11")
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
