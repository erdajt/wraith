package main

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/charmbracelet/x/ansi"
	"github.com/erdajt/wraith/internal/config"
	"github.com/erdajt/wraith/internal/session"
	"github.com/erdajt/wraith/internal/store"
	"github.com/erdajt/wraith/internal/terminal"
)

func TestInteractiveHistoricalPromptEditor(t *testing.T) {
	nvim, err := exec.LookPath("nvim")
	if err != nil {
		t.Skip("neovim is not installed")
	}

	root := t.TempDir()
	t.Setenv("WRAITH_TEST_WORKSPACE", root)
	t.Setenv("TERM", "xterm-256color")
	var requests atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/api/chat":
			requests.Add(1)
			fmt.Fprintln(w, `{"done":true,"message":{"role":"assistant","content":"explicit fork answer"}}`)
		case "/api/show":
			fmt.Fprint(w, `{"capabilities":["completion"],"model_info":{"family.context_length":32768}}`)
		default:
			fmt.Fprint(w, `{"models":[{"name":"fork-fixture"}]}`)
		}
	}))
	defer server.Close()
	c := config.Default()
	c.AutoStart, c.Titles, c.Animations, c.Tips = false, false, false, true
	c.Host, c.Model = server.URL, "fork-fixture"
	c.Clipboard = nil
	c.Terminal.Directory = root
	c.Editor = []string{nvim, "--clean", "-n", "-c", "set laststatus=2 statusline=historical-editor-ready"}
	if err := config.Save(root+"/config/config.yaml", c); err != nil {
		t.Fatal(err)
	}

	storage := store.Store{Root: root + "/data"}
	chat := session.New(c.Model)
	chat.Named, chat.Title, chat.Directory, chat.Provider = true, "editor fixture", root, c.Provider
	chat.Messages = []session.Message{{Role: "user", Content: "historical prompt"}, {Role: "assistant", Content: "original later reply"}}
	if err := storage.Save(chat); err != nil {
		t.Fatal(err)
	}
	file := filepath.Join(root, "keep.txt")
	if err := os.WriteFile(file, []byte("current workspace\n"), 0640); err != nil {
		t.Fatal(err)
	}

	p, err := terminal.Start([]string{os.Args[0], "-test.run=^TestTUIHelperProcess$", "--", "--session", chat.ID}, root, 100, 30)
	if err != nil {
		t.Fatal(err)
	}
	defer p.Close()
	screen := terminal.NewScreen(100, 30, 0)
	send := func(text string) {
		t.Helper()
		if err := p.Write([]byte(text)); err != nil {
			t.Fatal(err)
		}
	}
	wait := func(want, absent string) {
		t.Helper()
		deadline := time.NewTimer(20 * time.Second)
		defer deadline.Stop()
		for {
			visible := ansi.Strip(strings.Join(screen.Lines(false, "", ""), "\n"))
			if strings.Contains(visible, want) && (absent == "" || !strings.Contains(visible, absent)) {
				return
			}
			select {
			case event, ok := <-p.Events:
				if !ok || event.Err != nil {
					t.Fatalf("terminal ended before %q: %v\n%s", want, event.Err, visible)
				}
				if reply := screen.Feed(event.Data); len(reply) > 0 {
					send(string(reply))
				}
			case <-deadline.C:
				t.Fatalf("missing %q:\n%s", want, visible)
			}
		}
	}

	wait("original later reply", "")
	send("\tgg\r")
	wait("edit in editor", "")
	send("j\r")
	wait("historical-editor-ready", "")
	send("\x1bA revised 界\x1b:wq\r")
	wait("prompt updated", "historical-editor-ready")
	wait("historical prompt revised 界", "")
	if requests.Load() != 0 {
		t.Fatal("saving the historical editor sent a model request")
	}

	all, err := storage.List()
	if err != nil || len(all) != 2 {
		t.Fatalf("original and branch were not saved: %d, %v", len(all), err)
	}
	branch := ""
	for _, saved := range all {
		if saved.ID == chat.ID {
			if len(saved.Messages) != 2 || saved.Messages[1].Content != "original later reply" {
				t.Fatal("editor changed original history")
			}
		} else {
			branch = saved.ID
			if len(saved.Messages) != 0 || saved.Draft != "historical prompt revised 界\n" {
				t.Fatalf("editor did not save an unsent draft: %+v", saved)
			}
		}
	}
	content, err := os.ReadFile(file)
	if err != nil || string(content) != "current workspace\n" {
		t.Fatalf("historical edit changed working file: %q, %v", content, err)
	}
	info, err := os.Stat(file)
	if err != nil || info.Mode().Perm() != 0640 {
		t.Fatal("historical edit changed working file mode")
	}

	send("\x13")
	wait("explicit fork answer", "")
	if requests.Load() != 1 {
		t.Fatalf("explicit send made %d requests", requests.Load())
	}
	send("\x11")
	wait("wraith-test-complete", "")
	deadline := time.NewTimer(20 * time.Second)
	defer deadline.Stop()
	for {
		select {
		case _, ok := <-p.Events:
			if !ok {
				saved, err := storage.Load(branch)
				if err != nil || len(saved.Messages) != 2 || saved.Messages[0].Content != "historical prompt revised 界" {
					t.Fatalf("explicit send did not persist edited prompt: %+v, %v", saved, err)
				}
				return
			}
		case <-deadline.C:
			t.Fatal("workspace did not finish")
		}
	}
}
