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
func TestNoticesNameTheOutputFileOfSharedJobs(t *testing.T) {
	for _, hidden := range []bool{false, true} {
		a := fixture(t)
		seen := requests(a)
		a.approve(proposal{Command: "printf 'kept\\n'", Continue: true, Background: true, HideOutput: hidden})
		id := a.proposal.launch.ID
		a.runApproved()
		finishJobs(t, a)

		path := a.history().OutputPath(id)
		if data, err := os.ReadFile(path); hidden != os.IsNotExist(err) || !hidden && string(data) != "kept\n" {
			t.Fatalf("hidden=%t: output file: %q %v", hidden, data, err)
		}
		if len(*seen) != 2 {
			t.Fatalf("hidden=%t: expected a receipt and a completion, got %d calls", hidden, len(*seen))
		}
		for index, notice := range *seen {
			if strings.Contains(notice, "output file: "+path) == hidden {
				t.Fatalf("hidden=%t: notice %d names the output file wrongly: %s", hidden, index, notice)
			}
		}
	}
}

func TestNoticeOmitsAnOutputFileThatDoesNotExist(t *testing.T) {
	a := fixture(t)
	a.agentStopped = true
	r := runner.Record{ID: session.ID(), Session: a.Session.ID, Agent: true, ShareOutput: true, Command: "id", Status: "completed", Output: "uid=1000\n", Finished: time.Now()}
	a.pendingRuns[r.ID] = r
	a.deliverRuns()

	if len(a.Session.Messages) != 1 || strings.Contains(a.Session.Messages[0].Content, "output file") || a.Session.Messages[0].Evidence.File != "" {
		t.Fatalf("notice names a missing file: %s", a.Session.Messages[0].Content)
	}
}
