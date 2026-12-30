package ui

import (
	"os"
	"strings"
	"testing"
	"time"

	"github.com/erdajt/wraith/internal/runner"
	"github.com/erdajt/wraith/internal/session"
)

// TestNoticesNameTheOutputFileOfSharedJobs follows one background job from its receipt to its completion notice.
// the receipt names the file; the completion holds the whole output, so it has no file to point at.
func TestNoticesNameTheOutputFileOfSharedJobs(t *testing.T) {
	for _, hidden := range []bool{false, true} {
		a := jobbing(t)
		asked := 0
		a.gates = []gate{says("first", &asked, func(*pendingCall) (decision, error) { return decision{Verdict: "allow", Hidden: hidden}, nil })}
		seen := requests(a)
		id := startsJob(t, a, "apart")
		drain(t, a)
		answersJob(t, a)
		finishJobs(t, a)

		path := a.history().OutputPath(id)
		if data, err := os.ReadFile(path); hidden != os.IsNotExist(err) || !hidden && string(data) != "worked\n" {
			t.Fatalf("hidden=%t: output file: %q %v", hidden, data, err)
		}
		if len(*seen) != 2 {
			t.Fatalf("hidden=%t: expected a receipt and a completion, got %d calls", hidden, len(*seen))
		}
		if strings.Contains((*seen)[0], "output file: "+path) == hidden || strings.Contains((*seen)[1], "output file") {
			t.Fatalf("hidden=%t: a notice names the output file wrongly: %v", hidden, *seen)
		}
		if strings.Contains((*seen)[1], "output:\nworked\n") == hidden {
			t.Fatalf("hidden=%t: the completion carries the wrong output: %s", hidden, (*seen)[1])
		}
	}
}

func TestNoticeOmitsAnOutputFileThatDoesNotExist(t *testing.T) {
	a := fixture(t)
	a.agentStopped = true
	r := runner.Record{ID: session.ID(), Session: a.Session.ID, Agent: true, ShareOutput: true, Command: "id", Status: "completed", Output: "uid=1000\n", Finished: time.Now()}
	a.pendingRuns[r.ID] = r
	a.deliver()

	if len(a.Session.Messages) != 1 || strings.Contains(a.Session.Messages[0].Content, "output file") || a.Session.Messages[0].Evidence.File != "" {
		t.Fatalf("notice names a missing file: %s", a.Session.Messages[0].Content)
	}
}
