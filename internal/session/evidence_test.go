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
	if !strings.Contains(rendered, e.ID) || !strings.Contains(rendered, `"line":1`) || !strings.Contains(rendered, "wraith::TOKEN wraith::FIELD") {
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

		if strings.Contains(text, "output tools are unavailable") != hidden || !strings.Contains(text, "you will be notified when it finishes") {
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
		for _, want := range []string{"background command finished", "id: " + e.ID, "command: make", "status: failed", "exit: 2", "error: exit status 2"} {
			if !strings.Contains(text, want) {
				t.Fatalf("completion lost %q: %s", want, text)
			}
		}
		if strings.Contains(text, "never rendered") || strings.Contains(text, "output withheld") != hidden || strings.Contains(text, "read it with task_output") == hidden {
			t.Fatalf("completion carried output or the wrong output policy: %s", text)
		}
	}
}

func TestStoppedCommandNamesWhoStoppedIt(t *testing.T) {
	plain := func(s string) string { return s }
	for cause, who := range map[string]string{"user": "the user", "model": "the assistant", "decline": "a declined request", "quit": "wraith quitting"} {
		for _, kind := range []string{"result", "finished"} {
			for _, hidden := range []bool{false, true} {
				e := Evidence{ID: strings.Repeat("ab", 12), Kind: kind, Command: "sleep 30", Status: "cancelled", Stopped: cause, ExitCode: -1, Hidden: hidden}
				if text := e.Render(plain); !strings.Contains(text, "status: cancelled\nstopped by: "+who+"\nexit: -1") {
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

func TestOutputFileIsNamedOnlyForSharedOutput(t *testing.T) {
	redact := func(s string) string { return strings.ReplaceAll(s, "secret", "wraith::NAME") }
	for _, kind := range []string{"started", "finished", "result"} {
		e := Evidence{ID: strings.Repeat("ab", 12), Kind: kind, Command: "make", Status: "completed", File: "/data/secret/output/abab.log"}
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
