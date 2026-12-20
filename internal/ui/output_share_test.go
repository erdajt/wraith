package ui

import (
	"errors"
	"fmt"
	"os"
	"strings"
	"testing"
	"time"
	"unicode/utf8"

	"github.com/erdajt/wraith/internal/runner"
	"github.com/erdajt/wraith/internal/session"
)

func TestOutputStaysPrivateUntilExplicitSharing(t *testing.T) {
	for _, route := range []string{"approval", "fresh manual"} {
		t.Run(route, func(t *testing.T) {
			a := fixture(t)
			a.Config.Execution.Mode = "blocks"
			if route == "approval" {
				a.approve(proposal{Command: "printf private-evidence", Continue: true})
				a.runApproved()
				drain(t, a)
			} else {
				record, err := a.history().Run(t.Context(), runner.Record{ID: session.ID(), Session: a.Session.ID, Directory: a.Directory, Shell: "/bin/sh", Command: "printf private-evidence"}, nil)
				if err != nil || record.ExitCode != 0 {
					t.Fatalf("fresh manual command: %v", err)
				}
				a.showRun(record, record.Output)
				if _, err := a.Store.SessionInfo(a.Session.ID); !errors.Is(err, os.ErrNotExist) {
					t.Fatalf("fresh manual command unexpectedly saved its conversation: %v", err)
				}
			}

			if len(a.Session.Messages) != 0 {
				t.Fatal("default execution shared output")
			}

			if !strings.Contains(a.View(), "share to agent") {
				t.Fatal("share binding missing")
			}

			record := a.popup.Record
			a.loading = true
			a.menuKey(key(a.Config.Keys["output_share"]))
			pump(t, a, "explicit share inspection", func() bool { return a.historyWork == nil })

			if len(a.Session.Messages) != 1 || !strings.Contains(a.Session.Messages[0].Content, "private-evidence") {
				t.Fatal("explicit share lost output")
			}

			a.shareRun(record)

			if len(a.Session.Messages) != 1 {
				t.Fatal("output was shared twice")
			}

			saved, err := a.Store.Load(a.Session.ID)
			if err != nil || len(saved.SharedRuns) != 1 {
				t.Fatal("share state not persisted")
			}
		})
	}
}

func TestAutomaticSharingHidesManualAction(t *testing.T) {
	a := fixture(t)
	a.Config.Execution.AutoShare = "on"
	a.Session.SharedRuns = []string{"record"}
	a.showRun(runner.Record{ID: "record", ShareOutput: true, Finished: time.Now()}, "output")

	if strings.Contains(a.View(), "share to agent") {
		t.Fatal("automatic sharing still advertises manual action")
	}
}

func TestCompletionEvidenceReservesActualTail(t *testing.T) {
	for _, prefix := range []string{"prefix text", "前置出力"} {
		t.Run(prefix, func(t *testing.T) {
			a := fixture(t)
			a.Config.Execution.OutputContext = 512
			r := runner.Record{ShareOutput: true, Output: strings.Repeat(prefix+"\n", 40), Tail: "partial\n" + strings.Repeat("earlier tail\n", 30) + "final-error\n", TailOffset: 10000, TailLine: 1000, Truncated: true, Finished: time.Now()}
			e := a.commandEvidence(r)
			if !strings.HasSuffix(e.Output, "final-error\n") || len(e.Output) > 512 || !utf8.ValidString(e.Output) {
				t.Fatalf("invalid completion excerpt: %q", e.Output)
			}
			kept := strings.Count(e.Output[:strings.Index(e.Output, "[lines ")], "\n")
			if e.Lines != 1031 || e.GapFrom != int64(kept)+1 || !strings.Contains(e.Output, fmt.Sprintf("\n[lines %d-%d not shown]\nearlier tail\n", e.GapFrom, e.GapTo)) {
				t.Fatalf("the gap is not accounted for by line: lines=%d gap=%d-%d kept=%d in %q", e.Lines, e.GapFrom, e.GapTo, kept, e.Output)
			}
		})
	}
}

// TestResultKeepsTheStartAndTheEndOfLongOutput hands the model whole lines from both ends and the exact
// lines in between that it would have to ask for.
func TestResultKeepsTheStartAndTheEndOfLongOutput(t *testing.T) {
	a := fixture(t)
	var text strings.Builder
	for i := 1; i <= 100; i++ {
		fmt.Fprintf(&text, "line %d\n", i)
	}
	for name, tc := range map[string]struct {
		output          string
		lines, from, to int64
		want            string
	}{
		"long":  {text.String(), 100, 41, 80, "line 40\n[lines 41-80 not shown]\nline 81\n"},
		"short": {"only\nthese\n", 2, 0, 0, "only\nthese\n"},
		"empty": {"", 0, 0, 0, ""},
	} {
		e := a.commandEvidence(runner.Record{ShareOutput: true, Output: tc.output, Finished: time.Now()})
		if e.Lines != tc.lines || e.GapFrom != tc.from || e.GapTo != tc.to || !strings.Contains(e.Output, tc.want) || tc.lines > 2 && !strings.HasSuffix(e.Output, "line 100\n") {
			t.Errorf("%s: lines=%d gap=%d-%d output=%q", name, e.Lines, e.GapFrom, e.GapTo, e.Output)
		}
	}

	a.Config.Execution.OutputContext = 256
	e := a.commandEvidence(runner.Record{ShareOutput: true, Output: text.String(), Finished: time.Now()})
	if len(e.Output) > 256 || !strings.HasPrefix(e.Output, "line 1\n") || !strings.HasSuffix(e.Output, "line 100\n") || e.GapFrom < 2 || e.GapTo >= 100 ||
		!strings.Contains(e.Output, fmt.Sprintf("line %d\n[lines %d-%d not shown]\nline %d\n", e.GapFrom-1, e.GapFrom, e.GapTo, e.GapTo+1)) {
		t.Fatalf("a small budget lost an end or a whole line: gap=%d-%d %q", e.GapFrom, e.GapTo, e.Output)
	}
}
