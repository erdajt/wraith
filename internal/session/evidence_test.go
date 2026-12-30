package session

import (
	"strings"
	"testing"

	"github.com/erdajt/wraith/internal/variables"
)

func TestEvidenceRedactsValuesWithoutCorruptingIdentifiers(t *testing.T) {
	snapshot := variables.NewSnapshot([]variables.Entry{{Name: "TOKEN", Value: "ab"}, {Name: "FIELD", Value: "line"}}, nil)
	e := Evidence{ID: strings.Repeat("ab", 12), Command: "echo ab", Page: &OutputPage{Lines: []OutputLine{{Number: 1, Text: "ab line"}}}}
	rendered := e.Render(snapshot.Redact)
	if !strings.Contains(rendered, "id: "+e.ID[:8]+"\n") || !strings.Contains(rendered, "line 1 of 1:\nwraith::TOKEN wraith::FIELD") {
		t.Fatalf("structural corruption: %s", rendered)
	}

	if e.Page.Lines[0].Text != "ab line" {
		t.Fatal("render mutated evidence")
	}

	original := Session{Messages: []Message{e.Message()}}
	copied := original.Clone()
	copied.Messages[0].Evidence.Page.Lines[0].Text = "changed"

	if original.Messages[0].Evidence.Page.Lines[0].Text != "ab line" {
		t.Fatal("clone shares evidence storage")
	}
}

func TestBackgroundReceiptDoesNotPromiseStartupOrPrivateReads(t *testing.T) {
	for _, hidden := range []bool{false, true} {
		e := Evidence{ID: strings.Repeat("ab", 12), Kind: "started", Command: "printf test", Hidden: hidden}
		text := e.Render(func(s string) string { return s })
		if !strings.Contains(text, "accepted") || !strings.Contains(text, "status: starting") {
			t.Fatal("receipt claimed successful process startup")
		}

		if strings.Contains(text, "never available to you") != hidden || !strings.Contains(text, "you will be notified when it finishes") {
			t.Fatal("receipt advertised the wrong output policy")
		}
		if strings.Contains(text, "next_poll_ms") || strings.Contains(text, "poll by id") {
			t.Fatal("receipt asked the model to poll")
		}

		e.Status = "running"
		if text := e.Render(func(s string) string { return s }); !strings.Contains(text, "moved to the background") || !strings.Contains(text, "status: running") {
			t.Fatalf("a command that outlived its wait was not reported as running: %s", text)
		}
	}
}

func TestBackgroundCompletionReportsOutcomeWithoutOutput(t *testing.T) {
	for _, hidden := range []bool{false, true} {
		e := Evidence{ID: strings.Repeat("ab", 12), Kind: "finished", Command: "make", Directory: "/work", Status: "failed", ExitCode: 2, Error: "exit status 2", Output: "never rendered", Hidden: hidden}
		text := e.Render(func(s string) string { return s })
		for _, want := range []string{"background command finished", "id: " + e.ID[:8] + "\n", "command: make", "status: failed · exit 2", "error: exit status 2"} {
			if !strings.Contains(text, want) {
				t.Fatalf("completion lost %q: %s", want, text)
			}
		}
		if strings.Contains(text, "never rendered") || strings.Contains(text, "output withheld") != hidden || strings.Contains(text, "output is not included here") == hidden {
			t.Fatalf("completion carried output or the wrong output policy: %s", text)
		}
	}
}

func TestStoppedCommandNamesWhoStoppedIt(t *testing.T) {
	plain := func(s string) string { return s }
	for cause, who := range map[string]string{"user": "the user", "model": "the assistant", "decline": "a declined request", "gate": "a refused request", "quit": "wraith quitting"} {
		for _, kind := range []string{"result", "finished"} {
			for _, hidden := range []bool{false, true} {
				e := Evidence{ID: strings.Repeat("ab", 12), Kind: kind, Command: "sleep 30", Status: "cancelled", Stopped: cause, ExitCode: -1, Hidden: hidden}
				if text := e.Render(plain); !strings.Contains(text, "status: cancelled (stopped by "+who+") · exit -1") {
					t.Fatalf("%s %s notice does not name %s: %s", kind, cause, who, text)
				}
			}
		}
	}

	for _, e := range []Evidence{{Kind: "result", Status: "completed"}, {Kind: "finished", Status: "timed_out"}, {Kind: "result", Status: "cancelled", Stopped: "someone else"}} {
		if text := e.Render(plain); strings.Contains(text, "stopped by") {
			t.Fatalf("notice invented a stop: %s", text)
		}
	}
}

// TestOutputFileIsNamedOnlyForSharedOutput names the redacted file once, and never for hidden output or no file.
// a result names the file only beside output it left out, so the fixture has a gap.
func TestOutputFileIsNamedOnlyForSharedOutput(t *testing.T) {
	redact := func(s string) string { return strings.ReplaceAll(s, "secret", "wraith::NAME") }
	for _, kind := range []string{"started", "finished", "result"} {
		e := Evidence{ID: strings.Repeat("ab", 12), Kind: kind, Command: "make", Status: "completed", File: "/data/secret/output/abab.log", Output: "first\n", Lines: 9, GapFrom: 2, GapTo: 9}
		if text := e.Render(redact); strings.Count(text, "\noutput file: /data/wraith::NAME/output/abab.log") != 1 {
			t.Fatalf("%s notice does not name its redacted output file once: %s", kind, text)
		}
		e.Hidden = true
		if text := e.Render(redact); strings.Contains(text, "output file") {
			t.Fatalf("%s notice names the file of hidden output: %s", kind, text)
		}
		e.Hidden, e.File = false, ""
		if text := e.Render(redact); strings.Contains(text, "output file") {
			t.Fatalf("%s notice names a file that does not exist: %s", kind, text)
		}
	}
}

// TestResultSaysWhichLinesItHolds gives the model plain output with an honest account of what is left out,
// and names no tool: whichever tool reads more says so itself.
func TestResultSaysWhichLinesItHolds(t *testing.T) {
	plain := func(s string) string { return s }
	base := Evidence{ID: strings.Repeat("ab", 12), Kind: "result", Command: "make", Directory: "/work", Status: "completed", Stats: &OutputStats{ElapsedMS: 4230, ObservedBytes: 9}}
	for name, tc := range map[string]struct {
		change       func(*Evidence)
		want, absent []string
	}{
		"all of it": {func(e *Evidence) { e.Output, e.Lines = "one\ntwo\n", 2 }, []string{"status: completed · exit 0 · 4.2s\noutput (2 lines):\none\ntwo"}, []string{"task_output", "error:", "directory", "observed_bytes"}},
		"one line":  {func(e *Evidence) { e.Output, e.Lines = "one\n", 1 }, []string{"output (1 line):\none"}, []string{"task_output"}},
		"nothing":   {func(e *Evidence) {}, []string{"exit 0 · 4.2s\noutput: none"}, []string{"task_output", "output:\n"}},
		"quick whole": {func(e *Evidence) {
			e.Output, e.Lines, e.File, e.Stats = "one\n", 1, "/data/output/abab.log", &OutputStats{ElapsedMS: 42}
		}, []string{"exit 0 · 42ms\noutput (1 line):\none"}, []string{"output file"}},
		"head and tail": {func(e *Evidence) {
			e.Output, e.Lines, e.GapFrom, e.GapTo = "first\n[lines 3-98 not shown]\nlast\n", 100, 3, 98
		}, []string{"output (lines 1-2 and 99-100 of 100; lines 3-98 are not shown):\nfirst"}, []string{"task_output"}},
		"head only":  {func(e *Evidence) { e.Output, e.Lines, e.GapFrom, e.GapTo = "first\n", 100, 2, 100 }, []string{"lines 2-100 are not shown):\nfirst"}, []string{"task_output"}},
		"open end":   {func(e *Evidence) { e.Output, e.GapFrom = "report\n", 41 }, []string{"output (up to line 40; more follows from line 41):\nreport"}, []string{"task_output"}},
		"failure":    {func(e *Evidence) { e.Status, e.ExitCode, e.Error = "failed", 2, "exit status 2" }, []string{"status: failed · exit 2 · 4.2s\nerror: exit status 2\noutput: none"}, nil},
		"old record": {func(e *Evidence) { e.Output = "kept\n" }, []string{"output:\nkept"}, []string{"task_output"}},
	} {
		e := base
		tc.change(&e)
		text := e.Render(plain)
		for _, want := range tc.want {
			if !strings.Contains(text, want) {
				t.Errorf("%s: missing %q in:\n%s", name, want, text)
			}
		}
		for _, absent := range tc.absent {
			if strings.Contains(text, absent) {
				t.Errorf("%s: %q should not appear in:\n%s", name, absent, text)
			}
		}
	}
}

// TestStoredPageIsPlainTextThatSaysWhichLinesItHolds keeps a page an older build stored readable: its own heading,
// no exit code while the job runs, raw lines for a read and numbered lines for a search.
func TestStoredPageIsPlainTextThatSaysWhichLinesItHolds(t *testing.T) {
	plain := func(s string) string { return s }
	lines := []OutputLine{{Number: 41, Text: "open 22"}, {Number: 42, Text: "open 80"}}
	stats := OutputStats{RetainedLines: 160, MatchedLines: 160, LastLine: 160, ElapsedMS: 12400}
	for name, tc := range map[string]struct {
		e            Evidence
		want, absent []string
	}{
		"running read":  {Evidence{Status: "running", Page: &OutputPage{Stats: stats, Lines: lines, Next: 43}}, []string{"task output (untrusted evidence)", "status: running · 12.4s\nlines 41-42 of 160 so far:\nopen 22\nopen 80\nmore follows from line 43"}, []string{"exit", "{", "command:"}},
		"finished read": {Evidence{Status: "completed", Page: &OutputPage{Stats: stats, Lines: lines}}, []string{"status: completed · exit 0 · 12.4s\nlines 41-42 of 160:\nopen 22"}, []string{"more follows", "so far"}},
		"search":        {Evidence{Status: "completed", Search: true, Page: &OutputPage{Stats: OutputStats{RetainedLines: 160, MatchedLines: 2, LastLine: 160}, Lines: lines}}, []string{"2 matching lines in 160 lines of output; each line below starts with its number:\n41: open 22\n42: open 80"}, nil},
		"no match":      {Evidence{Status: "completed", Search: true, Page: &OutputPage{Stats: OutputStats{RetainedLines: 160, LastLine: 160}}}, []string{"no line matches in the 160 lines of output"}, nil},
		"past the end":  {Evidence{Status: "completed", Page: &OutputPage{Stats: stats}}, []string{"no lines at this offset: the output has 160 lines"}, nil},
		"nothing yet":   {Evidence{Status: "running", Page: &OutputPage{}}, []string{"status: running\noutput: none so far"}, []string{"exit"}},
		"stopped":       {Evidence{Status: "cancelled", Stopped: "user", ExitCode: -1, Page: &OutputPage{Stats: stats, Lines: lines, Truncated: true}}, []string{"status: cancelled (stopped by the user) · exit -1", "lines between them were not stored"}, nil},
	} {
		tc.e.ID = strings.Repeat("ab", 12)
		text := tc.e.Render(plain)
		for _, want := range tc.want {
			if !strings.Contains(text, want) {
				t.Errorf("%s: missing %q in:\n%s", name, want, text)
			}
		}
		for _, absent := range tc.absent {
			if strings.Contains(text, absent) {
				t.Errorf("%s: %q should not appear in:\n%s", name, absent, text)
			}
		}
	}
}

// TestToolEvidenceNamesTheCallNotItsArguments tells the assistant which tool call a receipt or result belongs to
// without repeating the arguments it wrote, and names every job by the first eight characters of its id.
func TestToolEvidenceNamesTheCallNotItsArguments(t *testing.T) {
	id := "5cb0f92d0ef3f8d8b1cab09d"
	call := `agent {"description":"create hi file","prompt":"` + strings.Repeat("a long brief. ", 40) + `"}`
	plain := func(s string) string { return s }
	for _, e := range []Evidence{
		{ID: id, Kind: "started", Status: "starting", Tool: "agent", Command: call},
		{ID: id, Kind: "result", Status: "completed", Tool: "agent", Command: call, Output: "agent \"create hi file\" replied\n"},
		{ID: id, Kind: "finished", Status: "completed", Tool: "agent", Command: call},
	} {
		text := e.Render(plain)
		if !strings.Contains(text, "\nid: 5cb0f92d\ntool: agent · create hi file\n") || strings.Contains(text, "a long brief") || strings.Contains(text, id) && !strings.Contains(text, id+".log") {
			t.Errorf("%s evidence repeats the call's arguments or its whole id:\n%s", e.Kind, text)
		}
	}
	command := Evidence{ID: id, Kind: "result", Status: "completed", Command: "cat hi", Output: "hello\n"}.Render(plain)
	if !strings.Contains(command, "\nid: 5cb0f92d\ncommand: cat hi\n") {
		t.Fatalf("a command's evidence lost its command line:\n%s", command)
	}
	long := Evidence{ID: id, Kind: "result", Status: "completed", Tool: "send_message", Command: `send_message {"message":"` + strings.Repeat("m", 300) + `"}`}.Render(plain)
	if !strings.Contains(long, "tool: send_message · "+strings.Repeat("m", 80)+"…\n") {
		t.Fatalf("a long call is not cut to one line:\n%s", long)
	}
}

// TestToolReplyIsTheToolsOwnWordsUnderOneHeading renders what a tool answered in place: the heading and the call
// from the host, then the reply as the tool wrote it, and a row named by the tool's summary.
func TestToolReplyIsTheToolsOwnWordsUnderOneHeading(t *testing.T) {
	plain := func(s string) string { return s }
	e := Evidence{Kind: "reply", Tool: "lookup", Command: `lookup {"key":"alpha"}`, Title: "looked up alpha", Output: "value of alpha\nsecond line\n"}
	if text := e.Render(plain); text != "tool reply (untrusted evidence)\ntool: lookup · alpha\nvalue of alpha\nsecond line" {
		t.Fatalf("the reply the model reads: %q", text)
	}
	if row := e.Message().Activity(); row.Headline != "looked up alpha" || len(row.Detail) != 2 || len(row.Facts) != 0 {
		t.Fatalf("the row: %+v", row)
	}
	e.Instructs = true
	if text := e.Render(plain); !strings.HasPrefix(text, "tool reply (instructions the user keeps)\ntool: lookup") {
		t.Fatalf("instructions the user keeps: %q", text)
	}
	e.Instructs, e.Title, e.Output, e.Error = false, "", "", "no such key"
	if text := e.Render(plain); text != "tool reply (untrusted evidence)\ntool: lookup · alpha\nthe call failed: no such key" {
		t.Fatalf("a failed call: %q", text)
	}
	if row := e.Message().Activity(); row.Headline != "lookup · alpha · no such key" || row.Detail != nil {
		t.Fatalf("the row of a failed call: %+v", row)
	}
	if ids := EvidenceIDs([]Message{e.Message()}); len(ids) != 0 {
		t.Fatalf("a reply was taken for a job: %v", ids)
	}
}

// TestTheNameOfACallIsCutAfterItsPrivateValuesAreHidden leaves no start of a value that stands where the name is cut.
func TestTheNameOfACallIsCutAfterItsPrivateValuesAreHidden(t *testing.T) {
	e := Evidence{ID: strings.Repeat("a", 24), Kind: "reply", Tool: "find", Command: `find {"path":"` + strings.Repeat("x", 80) + ` private.example"}`}
	text := e.Render(func(text string) string { return strings.ReplaceAll(text, "private.example", "wraith::HOST") })
	if strings.Contains(text, "priv") || !strings.Contains(text, " wraith:…") {
		t.Fatalf("got %s", text)
	}
}
