package ui

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/erdajt/wraith/internal/variables"
)

// TestShippedFileToolsSearch finds lines and files as git sees the folder, in pages that follow each other.
func TestShippedFileToolsSearch(t *testing.T) {
	quilled(t, func(a *App, call func(string, string) (string, string)) {
		for _, folder := range []string{"src/in", "built"} {
			if err := os.MkdirAll(filepath.Join(a.Directory, folder), 0o755); err != nil {
				t.Fatal(err)
			}
		}
		keep(t, a, ".gitignore", "built\n*.log\n")
		keep(t, a, "built/a.go", "func Key()\n")
		keep(t, a, "src/a.log", "func Key()\n")
		keep(t, a, "src/a.go", "one\nfunc Key()\nfunc key()\ntwo\nthree\nfour\nfunc Key()\n")
		keep(t, a, "src/in/b.ts", "func Key()\n")
		old := keep(t, a, "old.go", "none\n")
		if err := os.Chtimes(old, time.Now(), time.Now().Add(-time.Hour)); err != nil {
			t.Fatal(err)
		}

		for _, c := range []struct{ tool, arguments, text, row string }{
			{"grep", `{"pattern":"func Key"}`, "\"func Key\" in . · 3 matches in 2 files:\nsrc/a.go:2: func Key()\nsrc/a.go:7: func Key()\nsrc/in/b.ts:1: func Key()", `grep "func Key" in . · 3 matches in 2 files`},
			{"grep", `{"pattern":"^FUNC KEY","ignore_case":true,"context":1,"path":"src","glob":"*.go"}`, "src/a.go-1- one\nsrc/a.go:2: func Key()\nsrc/a.go:3: func key()\nsrc/a.go-4- two\n--\nsrc/a.go-6- four\nsrc/a.go:7: func Key()", `grep "^FUNC KEY" in src · 3 matches in 1 file`},
			{"grep", `{"pattern":"four","path":"src/a.go"}`, "src/a.go:6: four", `grep "four" in src/a.go · 1 match in 1 file`},
			{"grep", `{"pattern":"Key","path":"built"}`, "built/a.go:1: func Key()", `grep "Key" in built · 1 match in 1 file`},
			{"grep", `{"pattern":"nowhere"}`, `"nowhere" in . · no matches.`, `grep "nowhere" in . · no matches`},
			{"grep", `{"pattern":"Key","offset":3}`, `"Key" in . · no matches after the first 3.`, `grep "Key" in . · no matches after the first 3`},
			{"grep", `{"pattern":"wraith::NOBODY"}`, "no matches.", `grep "wraith::NOBODY" in . · no matches`},
			{"grep", `{"pattern":"(a"}`, "not searched: error parsing regexp: missing closing ): `(a`", `grep "(a" in . · failed`},
			{"grep", `{"pattern":"a","path":"gone"}`, "there is no gone.", `grep "a" in gone · no such path`},
			{"glob", `{"pattern":"**/*.go"}`, "\"**/*.go\" in . · 2 files:\nsrc/a.go\nold.go", `glob "**/*.go" in . · 2 files`},
			{"glob", `{"pattern":"` + a.Directory + `/src/*.go"}`, "1 file:\nsrc/a.go", ""},
			{"glob", `{"pattern":"` + a.Directory + `/*.go"}`, "1 file:\nold.go", ""},
			{"glob", `{"pattern":"/etc/*"}`, "not searched: the glob is not below the searched directory: give that one as path.", ""},
			{"grep", `{"pattern":"a","glob":"../*"}`, "not searched: a glob cannot lead out of the searched directory: give the other one as path.", ""},
			{"glob", `{"pattern":"*.md","path":"src"}`, `"*.md" in src · no files.`, `glob "*.md" in src · no files`},
			{"glob", `{"pattern":"*","path":"old.go"}`, "old.go is not a directory.", `glob "*" in old.go · not a directory`},
			{"grep", `{"pattern":"key","path":"` + a.Paths.Config + `/variables"}`, "not searched: that is where wraith keeps", ""},
		} {
			if text, row := call(c.tool, c.arguments); !strings.HasSuffix(text, c.text) && c.row != "" || !strings.Contains(text, c.text) || c.row != "" && row != c.row {
				t.Errorf("%s %s:\n%s\n%s", c.tool, c.arguments, text, row)
			}
		}

		keep(t, a, "src/many.txt", strings.Repeat("a line that is found\n", 450))
		seen, offset := 0, 0
		for page := range 4 {
			text, _ := call("grep", fmt.Sprintf(`{"pattern":"is found","offset":%d}`, offset))
			seen += strings.Count(text, "src/many.txt:")
			_, rest, more := strings.Cut(text, "repeat the call with offset ")
			if fmt.Sscanf(rest, "%d", &offset); more && offset != seen || !more && page != 2 {
				t.Errorf("page %d ends at %d after %d matches", page, offset, seen)
			}
			if !more {
				break
			}
		}
		if seen != 450 {
			t.Errorf("%d matches in all pages", seen)
		}
		for i := range 201 {
			keep(t, a, fmt.Sprintf("src/in/%d.md", i), "")
		}
		if text, row := call("glob", `{"pattern":"*.md"}`); !strings.Contains(text, "the 200 files changed last; narrow the pattern to see the others:") || !strings.HasSuffix(row, "the first 200 files") {
			t.Errorf("more files than are told:\n%.200s\n%s", text, row)
		}
	})
}

// TestShippedFileToolsFindNoPrivateValue whatever the pattern, and hide one that a long line would be cut in.
func TestShippedFileToolsFindNoPrivateValue(t *testing.T) {
	quilled(t, func(a *App, call func(string, string) (string, string)) {
		private(a, "TARGET=first.example")
		a.popup = nil
		keep(t, a, "hosts", "scan first.example\n")
		keep(t, a, "first.example.txt", "")
		keep(t, a, "long", strings.Repeat("a", longestRead-6)+"first.example and more\n")

		for arguments, want := range map[string]string{
			`{"pattern":"first"}`:                  "no matches.",
			`{"pattern":"scan f"}`:                 "no matches.",
			`{"pattern":"scan .{13}$"}`:            "no matches.",
			`{"pattern":"scan wraith::TARGET"}`:    "hosts:1: scan wraith::TARGET",
			`{"pattern":"and more","path":"long"}`: "wraith::TARGET and more",
		} {
			if text, row := call("grep", arguments); !strings.HasSuffix(text, want) || strings.Contains(text+row, "first.exa") {
				t.Errorf("%s:\n%s\n%s", arguments, text, row)
			}
		}
		if text, _ := call("glob", `{"pattern":"first*"}`); !strings.HasSuffix(text, "no files.") {
			t.Errorf("a name:\n%s", text)
		}
		if text, _ := call("glob", `{"pattern":"wraith::TARGET*"}`); !strings.HasSuffix(text, "\nwraith::TARGET.txt") {
			t.Errorf("a name by its reference:\n%s", text)
		}
		if text, _ := call("read", `{"path":"long"}`); strings.Contains(text, "afirst") || !strings.Contains(text, "[line cut") {
			t.Errorf("the reading ends in %q", text[max(0, len(text)-80):])
		}
		keep(t, a, "long", "end\n"+strings.Repeat("a", longestRead-6)+"first.example and more\n")
		if text, _ := call("edit", `{"path":"long","edits":[{"old_string":"end","new_string":"start"}]}`); strings.Contains(text, "afirst") || !strings.Contains(text, "[line cut") {
			t.Errorf("the reply to a change ends in %q", text[max(0, len(text)-80):])
		}
	})
}

// TestShippedFileToolsHideAValueOfSeveralLines whatever the line ends, in a reading, the replies to a change and what a
// checker quotes. all of them number the lines alike.
func TestShippedFileToolsHideAValueOfSeveralLines(t *testing.T) {
	tools := t.TempDir()
	if err := os.WriteFile(filepath.Join(tools, "luac"), []byte("#!/bin/sh\ngrep -q ^5 \"$2\" || exit 0\ncat \"$2\" >&2\nexit 1\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", tools+":"+os.Getenv("PATH"))
	quilled(t, func(a *App, call func(string, string) (string, string)) {
		if err := a.hidden.Add([]variables.Entry{{Name: "KEY", Value: "k1 alpha\nk2 beta\nk3 gamma"}}); err != nil {
			t.Fatal(err)
		}
		for _, ends := range []string{"\n", "\r\n"} {
			keep(t, a, "key.lua", strings.ReplaceAll("one\nk1 alpha\nk2 beta\nk3 gamma\nfive\nsix\nseven\n", "\n", ends))
			for _, c := range []struct{ tool, arguments, want string }{
				{"read", `{"path":"key.lua"}`, "1\tone\n2\twraith::KEY\n3\tfive\n4\tsix\n5\tseven"},
				{"edit", `{"path":"key.lua","edits":[{"old_string":"five\nnothing","new_string":"x"}]}`, "lines 3-4; copy old_string from it:\n2\twraith::KEY\n3\tfive\n4\tsix\n5\tseven"},
				{"edit", `{"path":"key.lua","edits":[{"old_string":"five","new_string":"5"}]}`, "at lines 1-5:\n1\tone\n2\twraith::KEY\n3\t5\n4\tsix"},
				{"grep", `{"pattern":"[a-z]","path":"key.lua","context":1}`, "key.lua:2: wraith::KEY\nkey.lua-3- 5"},
			} {
				if text, _ := call(c.tool, c.arguments); !strings.Contains(text, c.want) || strings.Contains(text, "alpha") || strings.Contains(text, "beta") || strings.Contains(text, "gamma") {
					t.Errorf("%s with %q:\n%s", c.arguments, ends, text)
				}
			}
		}
		keep(t, a, "key.lua", "one\nk1 alpha\nk2 beta\nk3 gamma\nfive\n")
		text, _ := call("edit", `{"path":"key.lua","edits":[{"old_string":"five","new_string":"5"}]}`)
		if !strings.Contains(text, "luac: one\nwraith::KEY\n5") {
			t.Errorf("the checker quotes the file:\n%s", text)
		}
	})
}

// TestShippedFileToolsNeverWriteAReferenceOverAText that nobody can fill in, nor change a part of one. what a
// conversation can fill in, and a file that writes about references, are changed like any other.
func TestShippedFileToolsNeverWriteAReferenceOverAText(t *testing.T) {
	const cannot, unknown = "cannot be filled in here", "nothing in it comes close"
	for name, hidden := range map[string]string{"KEY": "k1 alpha\nk2 beta\nk3 gamma", "OTHER": "single.example"} {
		before := "one\n" + hidden + "\nsix first.example\n"
		guide := "write wraith::" + name + " for it\n"
		for _, c := range []struct{ tool, arguments, told, holds string }{
			{"write", `"content":"one\nwraith::` + name + `\n6\n"`, cannot, before},
			{"edit", `"edits":[{"old_string":"one\n","new_string":"one\nwraith::` + name + `\n"}]`, cannot, before},
			{"edit", `"edits":[{"old_string":"wraith::` + name + `\nsix","new_string":"6"}]`, "leave references out of it", before},
			{"edit", `"edits":[{"old_string":"k2 beta","new_string":"k2 BETA"}]`, unknown, before},
			{"edit", `"edits":[{"old_string":"k2 delta","new_string":"k2 BETA"}]`, unknown, before},
			{"edit", `"edits":[{"old_string":"gle.exa","new_string":"x"}]`, unknown, before},
			{"edit", `"edits":[{"old_string":"one","new_string":"1"},{"old_string":"six wraith::TARGET","new_string":"wraith::TARGET 6"}]`, "with 2 edits", "1\n" + hidden + "\nfirst.example 6\n"},
			{"write", `"content":"wraith::TARGET\n"`, "replaced file with 1 line", "first.example\n"},
			{"edit", `"edits":[{"old_string":"write wraith::` + name + `","new_string":"wraith::` + name + `, or wraith::` + name + `,"}]`, "replaced 1 place", "wraith::" + name + ", or wraith::" + name + ", for it\n"},
		} {
			t.Run(name, func(t *testing.T) {
				quilled(t, func(a *App, call func(string, string) (string, string)) {
					private(a, "TARGET=first.example")
					a.popup = nil
					if err := a.hidden.Add([]variables.Entry{{Name: name, Value: hidden}}); err != nil {
						t.Fatal(err)
					}
					text := before
					if strings.Contains(c.arguments, "write wraith::") {
						text = guide
					}
					path := keep(t, a, "file", text)
					if c.tool == "write" {
						call("read", `{"path":"file"}`)
					}
					told, _ := call(c.tool, `{"path":"file",`+c.arguments+`}`)
					if held := read(t, path); held != c.holds || !strings.Contains(told, c.told) || strings.Contains(told, "alpha") || strings.Contains(told, "gamma") {
						t.Errorf("%s %s: the file holds %q\n%s", c.tool, c.arguments, held, told)
					}
				})
			})
		}
	}
}

// TestASearchThatCannotStartAsksAlike whether its path is there or not.
func TestASearchThatCannotStartAsksAlike(t *testing.T) {
	for _, path := range []string{"notes.txt", "gone.txt"} {
		a := filing(t, "manual")
		keep(t, a, "notes.txt", "one\n")
		cmd, _ := makes(a, "grep", `{"pattern":"(","path":"`+path+`"}`)
		runWorkspace(t, a, cmd, func(ctx context.Context, loop func(func() tea.Cmd)) error {
			if err := settled(ctx, loop, func() bool { return a.asking() != nil }); err != nil {
				return err
			}
			return choosing(ctx, loop, a, []string{"reject"})
		}, strings.NewReader(""))
	}
}

// TestShippedFileToolsUseTheNamesOfTheConversation when another one gave the same value another name before, and hide
// a value that a heading would be cut in.
func TestShippedFileToolsUseTheNamesOfTheConversation(t *testing.T) {
	quilled(t, func(a *App, call func(string, string) (string, string)) {
		if err := a.hidden.Add([]variables.Entry{{Name: "OTHER", Value: "first.example"}}); err != nil {
			t.Fatal(err)
		}
		private(a, "TARGET=first.example")
		a.popup = nil
		path := keep(t, a, "hosts", "scan first.example\n")
		keep(t, a, "first.example.txt", "found\n")
		deep := strings.Repeat("d", 74)
		if err := os.Mkdir(filepath.Join(a.Directory, deep), 0o755); err != nil {
			t.Fatal(err)
		}
		keep(t, a, deep+"/first.example", "found\n")

		for _, c := range []struct{ tool, arguments, want string }{
			{"read", `{"path":"hosts"}`, "1\tscan wraith::TARGET"},
			{"grep", `{"pattern":"scan wraith::TARGET"}`, "hosts:1: scan wraith::TARGET"},
			{"glob", `{"pattern":"wraith::TARGET.*"}`, "\nwraith::TARGET.txt"},
			{"grep", `{"pattern":"found","path":"wraith::TARGET.txt"}`, "wraith::TARGET.txt:1: found"},
			{"grep", `{"pattern":"found","path":"wraith::NOBODY.txt"}`, "there is no wraith::NOBODY.txt."},
			{"grep", `{"pattern":"found","path":"` + deep + `/first.example"}`, deep + "/wraith::TARGET:1: found"},
			{"edit", `{"path":"hosts","edits":[{"old_string":"scan wraith::TARGET","new_string":"probe wraith::TARGET"}]}`, "1\tprobe wraith::TARGET"},
		} {
			if text, row := call(c.tool, c.arguments); !strings.Contains(text, c.want) || strings.Contains(text+row, "OTHER") || strings.Contains(text+row, "first") {
				t.Errorf("%s:\n%s\n%s", c.arguments, text, row)
			}
		}
		if held := read(t, path); held != "probe first.example\n" {
			t.Errorf("the file holds %q", held)
		}
	})
}

// TestStoppingTheTurnEndsASearch that has far more to go through than it is given time for.
func TestStoppingTheTurnEndsASearch(t *testing.T) {
	a := filing(t, "auto")
	path := keep(t, a, "large", strings.Repeat("aaaaaaaaab\n", 380000))
	for i := range 2000 {
		if err := os.Link(path, fmt.Sprintf("%s%d", path, i)); err != nil {
			t.Fatal(err)
		}
	}
	searching := func() bool {
		stacks := make([]byte, 1<<20)
		return strings.Contains(string(stacks[:runtime.Stack(stacks, true)]), "files.Search(")
	}
	cmd, id := makes(a, "grep", `{"pattern":"(a|b)*c"}`)
	runWorkspace(t, a, cmd, func(ctx context.Context, loop func(func() tea.Cmd)) error {
		if err := settled(ctx, loop, searching); err != nil {
			return err
		}
		loop(func() tea.Cmd { a.interrupt(); return nil })
		return settled(ctx, loop, func() bool { return !searching() && !a.busy && a.taken() == nil && len(answersTo(a.Session, id)) == 1 })
	})
}

// longestRead is how many bytes of a line a reading holds.
const longestRead = 2000

// TestShippedFileToolsMakeSeveralEditsOrNone in one change, each to what the one before left.
func TestShippedFileToolsMakeSeveralEditsOrNone(t *testing.T) {
	const before = "one\ntwo\nthree\nthree\n"
	for name, c := range map[string]struct{ edits, told, holds string }{
		"apart":        {`{"old_string":"two","new_string":"2"},{"old_string":"one","new_string":"1"},{"old_string":"three","new_string":"3","replace_all":true}`, "replaced 4 places in notes.txt with 3 edits.", "1\n2\n3\n3\n"},
		"on the first": {`{"old_string":"one","new_string":"first\nsecond"},{"old_string":"second\ntwo","new_string":"2"}`, "replaced 2 places in notes.txt with 2 edits.", "first\n2\nthree\nthree\n"},
		"forgiven":     {`{"old_string":"one","new_string":"1"},{"old_string":"  two","new_string":"  2"}`, "with 2 edits. old_string of edit 2 was not in the file exactly as written: the indentation", "1\n2\nthree\nthree\n"},
		"none there":   {`{"old_string":"one\ntwo","new_string":"1"},{"old_string":"four","new_string":"4"}`, "nothing was changed: edit 2 of 2: old_string is not in notes.txt, and nothing in it comes close.", before},
		"close":        {`{"old_string":"one","new_string":"0\n1"},{"old_string":"two\nfour","new_string":"4"}`, "nothing was changed: edit 2 of 2: old_string is not in notes.txt as you wrote it. the closest text is at lines 2-3.", before},
		"taken":        {`{"old_string":"one","new_string":"1"},{"old_string":"one\ntwo","new_string":"2"}`, "nothing was changed: edit 2 of 2: an earlier edit of this call changed that text.", before},
		"two places":   {`{"old_string":"one","new_string":"1"},{"old_string":"three","new_string":"3"},{"old_string":"two","new_string":"2"}`, "nothing was changed: edit 2 of 3: old_string matches 2 places in notes.txt, at lines 3, 4.", before},
		"made twice":   {`{"old_string":"one","new_string":"two"},{"old_string":"two","new_string":"2"}`, "nothing was changed: edit 2 of 2: old_string matches 2 places once the edits before it are made.", before},
		"no change":    {`{"old_string":"one","new_string":"1"},{"old_string":"two","new_string":"two"}`, "nothing was changed: edit 2 of 2: old_string and new_string are the same.", before},
	} {
		t.Run(name, func(t *testing.T) {
			quilled(t, func(a *App, call func(string, string) (string, string)) {
				path := keep(t, a, "notes.txt", before)
				if text, _ := call("edit", `{"path":"notes.txt","edits":[`+c.edits+`]}`); !strings.Contains(text, c.told) || read(t, path) != c.holds {
					t.Errorf("the file holds %q:\n%s", read(t, path), text)
				}
			})
		})
	}
}
