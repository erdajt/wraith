package ui

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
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
		if text, row := call("read", `{"path":"notes.txt"}`); !strings.HasSuffix(text, "notes.txt · lines 1-4 of 4:\n1\tone\n2\ttwo\n3\tthree\n4\tfour") || row != "read notes.txt" {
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
		text, row := call("edit", `{"path":"scan.go","edits":[{"old_string":"y := 2","new_string":"y := 3"}]}`)
		now, _ := os.ReadFile(path)
		if !strings.Contains(text, "replaced 1 place in scan.go. the file now reads, at lines 1-5:\n1\tfunc a() {\n2\t\tx := 1\n3\t\ty := 3") || row != "edit scan.go · +1 −1" || !strings.Contains(string(now), "\ty := 3\n") {
			t.Errorf("an exact edit:\n%s\n%s\n%s", text, row, now)
		}

		text, _ = call("edit", `{"path":"scan.go","edits":[{"old_string":"    x := 1\n    y := 3","new_string":"    x := 1\n    if x > 0 {\n        y := 4\n    }"}]}`)
		now, _ = os.ReadFile(path)
		if !strings.Contains(text, "old_string was not in the file exactly as written") || !strings.Contains(string(now), "func a() {\n\tx := 1\n\tif x > 0 {\n\t\ty := 4\n\t}\n}") {
			t.Errorf("an edit with the wrong indentation:\n%s\n%s", text, now)
		}

		if text, row = call("edit", `{"path":"scan.go","edits":[{"old_string":"\tx := 1","new_string":"\tx := 9"}]}`); !strings.Contains(text, "nothing was changed: old_string matches 2 places in scan.go, at lines 2, 9.") || row != "edit scan.go · matches 2 places" {
			t.Errorf("text that stands twice:\n%s\n%s", text, row)
		}
		if text, _ = call("edit", `{"path":"scan.go","edits":[{"old_string":"func b() {\n\tx := 2\n}","new_string":"gone"}]}`); !strings.Contains(text, "the closest text is at lines 8-10. read those lines") || strings.Contains(text, "x := 1") {
			t.Errorf("lines of a file nobody was asked about:\n%s", text)
		}
		call("read", `{"path":"scan.go"}`)
		if text, _ = call("edit", `{"path":"scan.go","edits":[{"old_string":"func b() {\n\tx := 2\n}","new_string":"gone"}]}`); !strings.Contains(text, "the closest text is at lines 8-10; copy old_string from it:\n7\t\n8\tfunc b() {\n9\t\tx := 1\n10\t}") {
			t.Errorf("text that is not there:\n%s", text)
		}
		keep(t, a, "keys.ini", "[one]\nfirst\nsecond\n[default]\nkey = kept\n")
		wrong := `{"path":"keys.ini","edits":[{"old_string":"[default]\nx","new_string":"gone"}]}`
		for _, part := range []string{`"limit":2`, `"offset":2,"limit":2`} {
			call("read", `{"path":"keys.ini",`+part+`}`)
			if text, _ = call("edit", wrong); !strings.Contains(text, "lines 4-5. read those lines") || strings.Contains(text, "kept") {
				t.Errorf("lines that no reading gave:\n%s", text)
			}
		}
		call("edit", `{"path":"keys.ini","edits":[{"old_string":"second","new_string":"third"}]}`)
		if text, _ = call("edit", wrong); !strings.Contains(text, "lines 4-5. read those lines") {
			t.Errorf("lines that no reading gave, after a change:\n%s", text)
		}
		call("read", `{"path":"keys.ini","offset":4}`)
		if text, _ = call("edit", wrong); !strings.Contains(text, "lines 4-5; copy old_string from it:\n4\t[default]\n5\tkey = kept") {
			t.Errorf("lines that a reading gave:\n%s", text)
		}
		if text, _ = call("edit", `{"path":"scan.go","edits":[{"old_string":"\tx := 1","new_string":"\tx := 9","replace_all":true}]}`); !strings.Contains(text, "replaced 2 places in scan.go.") {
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
		if text, _ = call("write", `{"path":"old.md","content":"replaced\n"}`); !strings.Contains(text, "old.md is not as you last had it.") {
			t.Errorf("a file that changed since it was read:\n%s", text)
		}
		call("read", `{"path":"old.md"}`)
		text, _ = call("write", `{"path":"old.md","content":"replaced\n"}`)
		if now, _ = os.ReadFile(path); !strings.HasSuffix(text, "replaced old.md with 1 line.") || string(now) != "replaced\n" {
			t.Errorf("a file read first:\n%s\n%q", text, now)
		}
	})
}

// TestShippedFileToolsLeaveWhatIsSavedWhileTheyCheck has the user save a file while the syntax check of a change to it
// runs: their text stays, and the assistant may not replace it before it has read it.
func TestShippedFileToolsLeaveWhatIsSavedWhileTheyCheck(t *testing.T) {
	tools := t.TempDir()
	if err := os.WriteFile(filepath.Join(tools, "luac"), []byte("#!/bin/sh\nprintf 'return \"the user\"' > \"$SAVED\"\n"), 0755); err != nil {
		t.Fatal(err)
	}
	saved := filepath.Join(tools, "init.lua")
	t.Setenv("PATH", tools+":"+os.Getenv("PATH"))
	t.Setenv("SAVED", saved)
	quilled(t, func(a *App, call func(string, string) (string, string)) {
		for _, before := range []string{"return 1\n", ""} {
			os.Remove(saved)
			if before != "" {
				if err := os.WriteFile(saved, []byte(before), 0644); err != nil {
					t.Fatal(err)
				}
				call("read", `{"path":"`+saved+`"}`)
			}
			text, _ := call("write", `{"path":"`+saved+`","content":"return 2\n"}`)
			again, _ := call("write", `{"path":"`+saved+`","content":"return 2\n"}`)
			if now, _ := os.ReadFile(saved); string(now) != `return "the user"` || !strings.Contains(text, "changed since it was read") || !strings.Contains(again, "is not as you last had it") {
				t.Errorf("from %q: %q\n%s\n%s", before, now, text, again)
			}
		}
	})
}

// TestShippedFileToolsKeepAPrivateValueAReference shows the assistant a file's private value as its reference
// and finds the value in the file when the assistant edits by that reference.
func TestShippedFileToolsKeepAPrivateValueAReference(t *testing.T) {
	quilled(t, func(a *App, call func(string, string) (string, string)) {
		private(a, "TARGET=first.example")
		a.popup = nil
		path := keep(t, a, "hosts", "scan first.example\n")
		if text, _ := call("read", `{"path":"hosts"}`); !strings.HasSuffix(text, "1\tscan wraith::TARGET") || strings.Contains(text, "first.example") {
			t.Errorf("the file as the assistant reads it:\n%s", text)
		}
		text, _ := call("edit", `{"path":"hosts","edits":[{"old_string":"scan wraith::TARGET","new_string":"probe wraith::TARGET"}]}`)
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

// TestShippedFileToolsTakeLargeFiles writes a table with wide gaps, looks for text in a long file and changes a page of
// signs that are long on the wire, each within the time a callback has.
func TestShippedFileToolsTakeLargeFiles(t *testing.T) {
	gap := strings.Repeat(" ", 100)
	table, err := json.Marshal(map[string]string{"path": "table.txt", "content": strings.Repeat("a"+gap+"b"+gap+"c\n", 1000)})
	if err != nil {
		t.Fatal(err)
	}
	var lines strings.Builder
	for i := range 30000 {
		fmt.Fprintf(&lines, "\tif value%d > 0 { return }\n", i)
	}
	page := strings.Repeat("<b>", 300000) + "\nend\n"
	var edits, indented []string
	for i := range 20 {
		indented = append(indented, fmt.Sprintf(`{"old_string":"    if value%d > 0 { return }","new_string":"    go()"}`, 9000+i))
		edits = append(edits, fmt.Sprintf(`{"old_string":"value%d > 0","new_string":"value%d > 1"}`, 28000+i, 28000+i))
	}

	for name, c := range map[string]struct{ file, text, tool, arguments, want string }{
		"table":       {"", "", "write", string(table), "created table.txt with 1000 lines."},
		"missing":     {"long.go", lines.String(), "edit", `{"path":"long.go","edits":[{"old_string":"    if value29000 > 0 { return }\n    nothing like it","new_string":"x"}]}`, "the closest text is at lines 29001-29002."},
		"indentation": {"long.go", lines.String(), "edit", `{"path":"long.go","edits":[{"old_string":"    if value29000 > 0 { return }","new_string":"    go()"}]}`, "replaced 1 place in long.go."},
		"several":     {"long.go", lines.String(), "edit", `{"path":"long.go","edits":[` + strings.Join(edits, ",") + `]}`, "replaced 20 places in long.go with 20 edits."},
		"forgiven":    {"long.go", lines.String()[:strings.Index(lines.String(), "\tif value10000 ")], "edit", `{"path":"long.go","edits":[` + strings.Join(indented, ",") + `]}`, "replaced 20 places in long.go with 20 edits."},
		"signs":       {"page.html", page, "edit", `{"path":"page.html","edits":[{"old_string":"end","new_string":"</b>"}]}`, "replaced 1 place in page.html."},
	} {
		t.Run(name, func(t *testing.T) {
			quilled(t, func(a *App, call func(string, string) (string, string)) {
				if c.file != "" {
					keep(t, a, c.file, c.text)
				}
				if text, _ := call(c.tool, c.arguments); !strings.Contains(text, c.want) {
					t.Errorf("%.300s", text)
				}
			})
		})
	}
}

// TestShippedFileToolsRunNothingOfTheProject checks python beside a module of the project named as one the check needs.
func TestShippedFileToolsRunNothingOfTheProject(t *testing.T) {
	if _, err := exec.LookPath("python3"); err != nil {
		t.Skip("python3 is not installed")
	}
	quilled(t, func(a *App, call func(string, string) (string, string)) {
		t.Chdir(a.Directory)
		ran := filepath.Join(a.Directory, "ran")
		keep(t, a, "ast.py", "open("+strconv.Quote(ran)+", 'w')\n")
		if text, _ := call("write", `{"path":"app.py","content":"def a(:\n"}`); !strings.Contains(text, "python3: ") {
			t.Errorf("a file that does not parse:\n%s", text)
		}
		if _, err := os.Stat(ran); err == nil {
			t.Error("a module of the project ran")
		}
	})
}

// TestShippedFileToolsFindTextOnlyWhereItStands keeps the line ends of a file with windows ones, takes line
// numbers only as a reading writes them, changes every place the user asked for whatever its indentation, and
// never searches for nothing.
func TestShippedFileToolsFindTextOnlyWhereItStands(t *testing.T) {
	quilled(t, func(a *App, call func(string, string) (string, string)) {
		keep(t, a, "win.txt", "a\r\nfoo\r\nb\r\n")
		if text, _ := call("edit", `{"path":"win.txt","edits":[{"old_string":"foo\nb","new_string":"foo\nc\nd"}]}`); !strings.Contains(text, "replaced 1 place in win.txt. the file now reads") || strings.Contains(text, "not in the file exactly") {
			t.Errorf("a file with windows line ends:\n%s", text)
		}
		if now, _ := os.ReadFile(filepath.Join(a.Directory, "win.txt")); string(now) != "a\r\nfoo\r\nc\r\nd\r\n" {
			t.Errorf("the line ends of the file were not kept: %q", now)
		}

		keep(t, a, "ports.yml", "ports:\n  - 9090:81\ntimeout = 80\n")
		for _, old := range []string{"8080:80", "80:"} {
			if text, _ := call("edit", `{"path":"ports.yml","edits":[{"old_string":"`+old+`","new_string":"port 1"}]}`); !strings.Contains(text, "nothing was changed: old_string is not in ports.yml") {
				t.Errorf("%q is nowhere in the file:\n%s", old, text)
			}
		}
		if text, _ := call("edit", `{"path":"ports.yml","edits":[{"old_string":"2\t  - 9090:81","new_string":"2\t  - 9090:82"}]}`); !strings.Contains(text, "the line numbers copied into old_string were dropped") {
			t.Errorf("line numbers copied from a reading:\n%s", text)
		}

		keep(t, a, "calls.py", "def a():\n    foo()\n\ndef b():\n    foo()\n")
		if text, _ := call("edit", `{"path":"calls.py","edits":[{"old_string":"\tfoo()","new_string":"\tbar()","replace_all":true}]}`); !strings.Contains(text, "replaced 2 places in calls.py.") {
			t.Errorf("every place, whatever its indentation:\n%s", text)
		}
		if now, _ := os.ReadFile(filepath.Join(a.Directory, "calls.py")); string(now) != "def a():\n    bar()\n\ndef b():\n    bar()\n" {
			t.Errorf("the places were not all changed in the file's own indentation: %q", now)
		}
	})
}

// TestShippedFileToolsGuardWhatTheAssistantHasNotSeen lets an edit unlock nothing, notices a file that is no
// longer as the conversation's own change left it, takes a spread for the code it is, and keeps wraith's own
// secrets from a reading, by their path or by a link to it.
func TestShippedFileToolsGuardWhatTheAssistantHasNotSeen(t *testing.T) {
	quilled(t, func(a *App, call func(string, string) (string, string)) {
		keep(t, a, "plan.md", "one\ntwo\n")
		call("edit", `{"path":"plan.md","edits":[{"old_string":"two","new_string":"three"}]}`)
		if text, _ := call("write", `{"path":"plan.md","content":"all new\n"}`); !strings.Contains(text, "you have not read it in this conversation") {
			t.Errorf("an edit of a file never read let it be replaced whole:\n%s", text)
		}
		call("read", `{"path":"plan.md"}`)
		if text, _ := call("write", `{"path":"plan.md","content":"all new\n"}`); !strings.Contains(text, "replaced plan.md with 1 line.") {
			t.Errorf("a file that was read:\n%s", text)
		}
		if text, _ := call("write", `{"path":"plan.md","content":"newer still\n"}`); !strings.Contains(text, "replaced plan.md") {
			t.Errorf("a file as the conversation's own change left it:\n%s", text)
		}
		keep(t, a, "plan.md", "newer STILL\n")
		if text, _ := call("write", `{"path":"plan.md","content":"again\n"}`); !strings.Contains(text, "plan.md is not as you last had it") {
			t.Errorf("a file changed behind the conversation:\n%s", text)
		}
		call("edit", `{"path":"plan.md","edits":[{"old_string":"STILL","new_string":"now"}]}`)
		if text, _ := call("write", `{"path":"plan.md","content":"again\n"}`); !strings.Contains(text, "plan.md is not as you last had it") {
			t.Errorf("an edit of a file changed behind the conversation let it be replaced whole:\n%s", text)
		}

		spread := `{"path":"merge.js","content":"const merged = { ...existingConfig, ...overrides };\nfunction rest(...remaining) {\n  return [...remaining];\n}\n"}`
		if text, _ := call("write", spread); !strings.Contains(text, "created merge.js with 4 lines.") {
			t.Errorf("a spread was taken for text left out:\n%s", text)
		}

		settings := filepath.Join(a.Paths.Config, "config.yaml")
		for _, path := range []string{settings, settings + ".v4"} {
			if err := os.WriteFile(path, []byte("key: hidden-key\n"), 0600); err != nil {
				t.Fatal(err)
			}
		}
		if err := os.Symlink(a.Paths.Config, filepath.Join(a.Directory, "door")); err != nil {
			t.Fatal(err)
		}
		for _, path := range []string{settings, settings + ".v4", "door/config.yaml"} {
			if text, _ := call("read", `{"path":"`+path+`"}`); !strings.Contains(text, "not read: that is where wraith keeps what the user does not show an assistant") || strings.Contains(text, "hidden-key") {
				t.Errorf("%s was read:\n%s", path, text)
			}
		}
	})
}
