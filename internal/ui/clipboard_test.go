package ui

import (
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/erdajt/wraith/internal/vim"
)

func clipboardPipe(t *testing.T, path string) *os.File {
	t.Helper()
	if err := syscall.Mkfifo(path, 0600); err != nil {
		t.Fatal(err)
	}
	pipe, err := os.OpenFile(path, os.O_RDWR|syscall.O_NONBLOCK, 0600)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { pipe.Close() })
	if err := pipe.SetReadDeadline(time.Now().Add(5 * time.Second)); err != nil {
		t.Fatal(err)
	}
	return pipe
}

func TestClipboardKeepsOnlyNewestWaitingCopy(t *testing.T) {
	a := fixture(t)
	dir := t.TempDir()
	ready, gate := clipboardPipe(t, dir+"/ready"), clipboardPipe(t, dir+"/gate")
	a.Config.Clipboard = []string{"/bin/sh", "-c", `cat > "$1/first"; printf x > "$1/ready"; read value < "$1/gate"; cat "$1/first" > "$1/clipboard"`, "copy", dir}
	command := a.copyText("first", false)
	finished := make(chan tea.Msg, 1)
	go func() { finished <- command() }()
	var signal [1]byte
	if _, err := ready.Read(signal[:]); err != nil {
		t.Fatal(err)
	}

	a.Config.Clipboard = []string{"/bin/sh", "-c", `cat > "$1/clipboard"; printf x >> "$1/starts"`, "copy", dir}
	if a.copyText("discard queued", false) != nil || a.copyText("界é🙂", false) != nil || string(a.Prompt.Register) != "界é🙂" {
		t.Fatal("copy queue launched early or delayed the register")
	}
	a.Config.Clipboard[2] = `cat > "$1/wrong"`
	if _, err := gate.WriteString("go\n"); err != nil {
		t.Fatal(err)
	}
	result := <-finished
	_, next := a.Update(result)
	if next == nil || a.notice != "4 characters copied to wraith register" {
		t.Fatal("old completion replaced new feedback or did not drain the queue")
	}
	a.Update(result)
	a.Update(next())
	text, err := os.ReadFile(dir + "/clipboard")
	starts, startsErr := os.ReadFile(dir + "/starts")
	if err != nil || startsErr != nil || string(text) != "界é🙂" || string(starts) != "x" || a.notice != "4 characters copied" || a.clipboard != (clipboardState{}) {
		t.Fatalf("latest copy or cleanup failed: bytes=%q starts=%q notice=%q errors=%v/%v", text, starts, a.notice, err, startsErr)
	}
}

func TestClipboardFeedbackCountsAndOwnership(t *testing.T) {
	for _, change := range []string{"success", "failure", "notice", "owner", "session", "prompt", "disabled", "close"} {
		t.Run(change, func(t *testing.T) {
			a := fixture(t)
			path := filepath.Join(t.TempDir(), "clipboard")
			a.Config.Clipboard = []string{"/bin/sh", "-c", `cat > "$1"`, "copy", path}
			if change == "failure" {
				a.Config.Clipboard = []string{"/bin/sh", "-c", "exit 1"}
			}
			command := a.copyText("界\n", true)
			if a.notice != "2 characters copied to wraith register" || string(a.Prompt.Register) != "界\n" || !a.Prompt.Linewise {
				t.Fatal("register count or linewise semantics changed")
			}
			want := "2 characters copied to wraith register"
			switch change {
			case "success":
				want = "1 characters copied"
			case "failure":
				want += "; system clipboard failed"
			case "notice":
				a.notice = "newer feedback"
				a.Update(nil)
				a.notice = want
			case "session":
				id := a.Session.ID
				a.Session.ID = "other"
				a.Update(nil)
				a.Session.ID = id
			case "owner":
				replies(a, func(string) string { return "finished" })
				owner := a.Session.ID
				child := begin(t, a, conversationSpec{Prompt: "task", Label: "scout"})
				a.watch(child.Session.ID)
				a.Update(nil)
				a.watch(owner)
				ended(t, a, child)
				a.notice = want
			case "prompt":
				prompt := a.Prompt
				a.Prompt = vim.New()
				a.Update(nil)
				a.Prompt = prompt
			case "disabled":
				a.Config.Clipboard = []string{"/bin/sh", "-c", `cat > "$1"`, "copy", path + ".queued"}
				if a.copyText("queued", false) != nil {
					t.Fatal("queued copy started before the active command finished")
				}
				a.Config.Clipboard = nil
				a.copyText("new", false)
				want = "3 characters copied to wraith register"
			case "close":
				a.Close()
			}
			_, next := a.Update(command())
			if next != nil {
				t.Fatal("disabled or completed clipboard retained queued work")
			}
			if a.notice != want || a.clipboard != (clipboardState{}) {
				t.Fatalf("feedback ownership or cleanup: %q, want %q", a.notice, want)
			}
			if change == "success" {
				text, err := os.ReadFile(path)
				if err != nil || string(text) != "界" {
					t.Fatalf("linewise clipboard bytes %q: %v", text, err)
				}
			} else if change == "close" {
				if _, err := os.Stat(path); !os.IsNotExist(err) {
					t.Fatal("a prepared command launched after Close")
				}
			}
		})
	}
}

func TestClipboardDaemonSurvivesOnlySuccessfulLauncher(t *testing.T) {
	for _, outcome := range []string{"success", "failure", "timeout", "close"} {
		t.Run(outcome, func(t *testing.T) {
			a := fixture(t)
			dir := t.TempDir()
			t.Cleanup(func() {
				data, _ := os.ReadFile(dir + "/pid")
				if pid, err := strconv.Atoi(string(data)); err == nil && pid > 0 {
					_ = syscall.Kill(pid, syscall.SIGKILL)
				}
			})
			ready, gate := clipboardPipe(t, dir+"/ready"), clipboardPipe(t, dir+"/gate")
			script := `cat > /dev/null; (printf x > "$1/ready"; read value < "$1/gate"; printf alive > "$1/child") & child=$!; printf '%s' "$child" > "$1/pid"; `
			switch outcome {
			case "success":
				script += "exit 0"
			case "failure":
				script += `read value < "$1/release"; exit 1`
			default:
				script += "wait"
			}
			release := clipboardPipe(t, dir+"/release")
			a.Config.Clipboard = []string{"/bin/sh", "-c", script, "copy", dir}
			command := a.copyText("start", false)
			finished := make(chan tea.Msg, 1)
			go func() { finished <- command() }()
			var signal [1]byte
			if _, err := ready.Read(signal[:]); err != nil {
				t.Fatal(err)
			}
			a.Config.Clipboard = []string{"/bin/sh", "-c", `cat > "$1/latest"`, "copy", dir}
			a.copyText("latest", false)
			if outcome == "close" {
				a.Close()
			} else if outcome == "failure" {
				if _, err := release.WriteString("go\n"); err != nil {
					t.Fatal(err)
				}
			}
			_, next := a.Update(<-finished)
			if outcome == "close" {
				if next != nil {
					t.Fatal("Close launched queued clipboard work")
				}
			} else {
				if next == nil {
					t.Fatal("completed launcher did not advance queued clipboard work")
				}
				a.Update(next())
				text, err := os.ReadFile(dir + "/latest")
				if err != nil || string(text) != "latest" {
					t.Fatalf("latest clipboard write failed: %q %v", text, err)
				}
			}

			pid, err := os.ReadFile(dir + "/pid")
			if err != nil {
				t.Fatal(err)
			}
			if _, err := gate.WriteString("go\n"); err != nil {
				t.Fatal(err)
			}
			deadline := time.NewTimer(time.Second)
			defer deadline.Stop()
			ticker := time.NewTicker(time.Millisecond)
			defer ticker.Stop()
			for {
				status, statErr := os.ReadFile("/proc/" + string(pid) + "/stat")
				if os.IsNotExist(statErr) || strings.Contains(string(status), ") Z ") {
					break
				}
				select {
				case <-deadline.C:
					t.Fatal("clipboard child did not finish")
				case <-ticker.C:
				}
			}
			text, err := os.ReadFile(dir + "/child")
			if outcome == "success" && (err != nil || string(text) != "alive") || outcome != "success" && !os.IsNotExist(err) {
				t.Fatalf("daemon lifetime %s: %q %v", outcome, text, err)
			}
		})
	}
}
