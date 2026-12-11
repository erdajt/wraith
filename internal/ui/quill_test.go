package ui

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	tea "github.com/charmbracelet/bubbletea"
)

// quilled loads the shipped file tools into a conversation in auto mode that works in a directory of its own,
// and hands the test a way to have the assistant call one and read what came back.
func quilled(t *testing.T, work func(a *App, call func(tool, arguments string) (text, row string))) {
	t.Helper()
	a := pluginFixture(t, `require("quill").setup()`, shippedRoot(t, "quill", "WRAITH_QUILL_SOURCE", "quill"))
	a.Directory = t.TempDir()
	a.Config.Terminal.Directory = a.Directory
	a.Config.Execution.Mode = "auto"
	a.Config = a.Config.WithModelContext(a.Session.Model, 1<<17)
	modelCalls(a, func(string) string { return "noted" })
	runWorkspace(t, a, a.announceReady(), func(ctx context.Context, loop func(func() tea.Cmd)) error {
		if err := settled(ctx, loop, func() bool { return offered(a, "read") && offered(a, "edit") && offered(a, "write") }); err != nil {
			return err
		}
		var failed error
		work(a, func(tool, arguments string) (string, string) {
			text, row, err := asked(ctx, loop, a, tool, arguments)
			if err != nil && failed == nil {
				failed = err
			}
			return strings.TrimPrefix(text[strings.Index(text, "\n")+1:], "tool: "), row
		})
		return failed
	})
}

// keep writes a file of the conversation's directory.
func keep(t *testing.T, a *App, name, text string) string {
	t.Helper()
	path := filepath.Join(a.Directory, name)
	if err := os.WriteFile(path, []byte(text), 0644); err != nil {
		t.Fatal(err)
	}
	return path
}

// TestShippedFileToolsReadAFileInNumberedLines reads a file whole, from an offset with a limit and from its end,
// lists a directory and says what is not there.
func TestShippedFileToolsReadAFileInNumberedLines(t *testing.T) {
	quilled(t, func(a *App, call func(string, string) (string, string)) {
		keep(t, a, "notes.txt", "one\ntwo\nthree\nfour\n")
		if text, row := call("read", `{"path":"notes.txt"}`); !strings.HasSuffix(text, "notes.txt · lines 1-4 of 4:\n1\tone\n2\ttwo\n3\tthree\n4\tfour") || row != "read notes.txt · lines 1-4 of 4" {
			t.Errorf("the whole file:\n%s\n%s", text, row)
		}
		if text, _ := call("read", `{"path":"notes.txt","offset":2,"limit":2}`); !strings.HasSuffix(text, "notes.txt · lines 2-3 of 4; more follows: repeat the call with offset 4:\n2\ttwo\n3\tthree") {
			t.Errorf("a part of it:\n%s", text)
		}
		if text, _ := call("read", `{"path":"notes.txt","offset":-1}`); !strings.HasSuffix(text, "lines 4-4 of 4:\n4\tfour") {
			t.Errorf("its end:\n%s", text)
		}
		if text, row := call("read", `{"path":"."}`); !strings.Contains(text, "is a directory of 1 entry:\nnotes.txt") || !strings.HasPrefix(row, "listed ") {
			t.Errorf("the directory:\n%s\n%s", text, row)
		}
		if text, row := call("read", `{"path":"gone.txt"}`); !strings.HasSuffix(text, "there is no gone.txt.") || row != "read gone.txt · no such file" {
			t.Errorf("a file that is not there:\n%s\n%s", text, row)
		}
	})
}

// TestShippedFileToolsEditTheOnePlaceTheTextNames changes a file where the text stands, forgives indentation the
// assistant got wrong, and changes nothing where the text stands twice or not at all.
func TestShippedFileToolsEditTheOnePlaceTheTextNames(t *testing.T) {
	quilled(t, func(a *App, call func(string, string) (string, string)) {
		path := keep(t, a, "scan.go", "func a() {\n\tx := 1\n\ty := 2\n}\n\nfunc b() {\n\tx := 1\n}\n")
		text, row := call("edit", `{"path":"scan.go","old_string":"y := 2","new_string":"y := 3"}`)
		now, _ := os.ReadFile(path)
		if !strings.Contains(text, "replaced 1 place in scan.go. the file now reads, at lines 1-5:\n1\tfunc a() {\n2\t\tx := 1\n3\t\ty := 3") || row != "edit scan.go · +1 −1" || !strings.Contains(string(now), "\ty := 3\n") {
			t.Errorf("an exact edit:\n%s\n%s\n%s", text, row, now)
		}

		text, _ = call("edit", `{"path":"scan.go","old_string":"    x := 1\n    y := 3","new_string":"    x := 1\n    if x > 0 {\n        y := 4\n    }"}`)
		now, _ = os.ReadFile(path)
		if !strings.Contains(text, "old_string was not in the file exactly as written") || !strings.Contains(string(now), "func a() {\n\tx := 1\n\tif x > 0 {\n\t\ty := 4\n\t}\n}") {
			t.Errorf("an edit with the wrong indentation:\n%s\n%s", text, now)
		}

		if text, row = call("edit", `{"path":"scan.go","old_string":"\tx := 1","new_string":"\tx := 9"}`); !strings.Contains(text, "nothing was changed: old_string matches 2 places in scan.go, at lines 2, 9.") || row != "edit scan.go · matches 2 places" {
			t.Errorf("text that stands twice:\n%s\n%s", text, row)
		}
		if text, _ = call("edit", `{"path":"scan.go","old_string":"func b() {\n\tx := 2\n}","new_string":"gone"}`); !strings.Contains(text, "the closest text is at lines 8-10; copy old_string from it:\n7\t\n8\tfunc b() {\n9\t\tx := 1\n10\t}") {
			t.Errorf("text that is not there:\n%s", text)
		}
		if text, _ = call("edit", `{"path":"scan.go","old_string":"\tx := 1","new_string":"\tx := 9","replace_all":true}`); !strings.Contains(text, "replaced 2 places in scan.go.") {
			t.Errorf("every place:\n%s", text)
		}
	})
}

// TestShippedFileToolsWriteAWholeFileTheAssistantHasSeen creates a file, refuses to replace one the assistant
// has not read or one that changed since, and refuses content that stands for text left out.
func TestShippedFileToolsWriteAWholeFileTheAssistantHasSeen(t *testing.T) {
	quilled(t, func(a *App, call func(string, string) (string, string)) {
		text, row := call("write", `{"path":"docs/new.md","content":"# title\n"}`)
		now, _ := os.ReadFile(filepath.Join(a.Directory, "docs", "new.md"))
		if !strings.HasSuffix(text, "created docs/new.md with 1 line.") || row != "write docs/new.md · +1 −0" || string(now) != "# title\n" {
			t.Errorf("a new file:\n%s\n%s\n%q", text, row, now)
		}

		path := keep(t, a, "old.md", "kept\n")
		if text, row = call("write", `{"path":"old.md","content":"replaced\n"}`); !strings.Contains(text, "nothing was written: old.md exists and you have not read it in this conversation.") || row != "write old.md · not read yet" {
			t.Errorf("a file not read yet:\n%s\n%s", text, row)
		}
		call("read", `{"path":"old.md"}`)
		if text, _ = call("write", `{"path":"old.md","content":"first\n// ... rest of the file unchanged ...\n"}`); !strings.Contains(text, "line 2 of the content stands for text you left out") {
			t.Errorf("content that leaves text out:\n%s", text)
		}
		if err := os.WriteFile(path, []byte("changed by someone else, and longer\n"), 0644); err != nil {
			t.Fatal(err)
		}
		if text, _ = call("write", `{"path":"old.md","content":"replaced\n"}`); !strings.Contains(text, "old.md changed after you read it.") {
			t.Errorf("a file that changed since it was read:\n%s", text)
		}
		call("read", `{"path":"old.md"}`)
		text, _ = call("write", `{"path":"old.md","content":"replaced\n"}`)
		if now, _ = os.ReadFile(path); !strings.HasSuffix(text, "replaced old.md with 1 line.") || string(now) != "replaced\n" {
			t.Errorf("a file read first:\n%s\n%q", text, now)
		}
	})
}

// TestShippedFileToolsKeepAPrivateValueAReference shows the assistant a file's private value as its reference
// and finds the value in the file when the assistant edits by that reference.
func TestShippedFileToolsKeepAPrivateValueAReference(t *testing.T) {
	quilled(t, func(a *App, call func(string, string) (string, string)) {
		a.environmentCommand("set TARGET=first.example", false)
		a.popup = nil
		path := keep(t, a, "hosts", "scan first.example\n")
		if text, _ := call("read", `{"path":"hosts"}`); !strings.HasSuffix(text, "1\tscan wraith::TARGET") || strings.Contains(text, "first.example") {
			t.Errorf("the file as the assistant reads it:\n%s", text)
		}
		text, _ := call("edit", `{"path":"hosts","old_string":"scan wraith::TARGET","new_string":"probe wraith::TARGET"}`)
		if now, _ := os.ReadFile(path); string(now) != "probe first.example\n" || strings.Contains(text, "first.example") {
			t.Errorf("the file holds %q after the edit:\n%s", now, text)
		}
		for _, m := range a.Session.Messages {
			if m.Evidence != nil && strings.Contains(m.Evidence.Diff+m.Evidence.Output+m.Evidence.Command, "first.example") {
				t.Errorf("the conversation keeps the value: %+v", m.Evidence)
			}
		}
	})
}

// TestShippedFileToolsSayWhenAChangeLeavesAFileThatDoesNotParse makes the change and tells the assistant what
// the language's own checker found, in the file's name; a sound file gets no such word.
func TestShippedFileToolsSayWhenAChangeLeavesAFileThatDoesNotParse(t *testing.T) {
	quilled(t, func(a *App, call func(string, string) (string, string)) {
		if text, _ := call("write", `{"path":"sound.json","content":"{\"a\": 1}\n"}`); strings.Contains(text, "does not parse") {
			t.Errorf("a sound file:\n%s", text)
		}
		text, _ := call("write", `{"path":"broken.json","content":"{\"a\": \n"}`)
		if _, err := os.Stat(filepath.Join(a.Directory, "broken.json")); err != nil || !strings.Contains(text, "the file does not parse as it would now stand; fix it with another change:\njson: ") {
			t.Errorf("a file that does not parse:\n%s\n%v", text, err)
		}
		if _, err := exec.LookPath("gofmt"); err != nil {
			return
		}
		if text, _ = call("write", `{"path":"broken.go","content":"package scan\n\nfunc a() {\n"}`); !strings.Contains(text, "gofmt: ") || !strings.Contains(text, "broken.go:") || strings.Contains(text, "check-") {
			t.Errorf("a go file that does not parse:\n%s", text)
		}
	})
}
