package ui

import (
	"os"
	"strings"
	"testing"

	"github.com/erdajt/wraith/internal/distribution"
	"github.com/erdajt/wraith/internal/plugin"
)

// jobsPageApp attaches the distributed tasks package, page and strip, to an isolated ui fixture.
func jobsPageApp(t *testing.T, options string) *App {
	t.Helper()
	directory := os.Getenv("WRAITH_TASKS_SOURCE")
	if directory == "" {
		selected, err := distribution.Prepare(t.Context(), "tasks", t.TempDir(), 2)
		if err != nil {
			t.Fatal(err)
		}
		directory = selected.Path
	}
	a := pluginFixture(t, `require("wraith.tasks").setup(`+options+`)`, plugin.PackageRoot{Directory: directory, Namespaces: []string{"wraith.tasks"}})
	a.width, a.height = 120, 40
	return a
}

// TestThePageOfJobsListsFollowsAndStopsThem opens the jobs in one floating window in place of the list, stops
// the one under the cursor without leaving the page, and opens an output to follow it as it is written.
func TestThePageOfJobsListsFollowsAndStopsThem(t *testing.T) {
	a := jobsPageApp(t, `{ tools = false, strip = false }`)
	a.approve(proposal{Command: "printf first; sleep 30", Title: "scan the lab"})
	a.runApproved()
	drain(t, a)
	id := a.activeRun.ID
	a.observeWorkspaceServices()
	applyPluginEvents(t, a, a.flushWorkspaceEvents())
	applyPluginEvents(t, a, a.runCommand("jobs"))
	reader := a.inputReader()
	if a.popup != nil || reader == nil || !strings.HasPrefix(reader.Buffer.String(), "● scan the lab  running ") {
		t.Fatalf("the page of jobs did not open in place of the list: %q %q", a.notice, readerText(a))
	}
	if index := a.plugins.Surfaces().Index(); len(index.Windows) != 1 || index.Windows[0].Kind != "float" || index.Windows[0].Position != "center" {
		t.Fatalf("the page is not one window in the middle: %+v", index.Windows)
	}

	applyPluginEvents(t, a, a.key(key("f")))
	if a.popup == nil || a.popup.Kind != "run-output" || !a.popup.Reader.Follow || a.popup.Record.ID != id || len(a.plugins.Surfaces().Index().Windows) != 0 {
		t.Fatalf("f did not open the output to follow it: %q", a.notice)
	}
	if a.readerKey(key("j")); a.popup.Reader.Follow {
		t.Fatal("moving the cursor did not end the following")
	}
	a.readerKey(key("q"))

	applyPluginEvents(t, a, a.runCommand("jobs"))
	applyPluginEvents(t, a, a.key(key("x")))
	finishJobs(t, a)
	if len(a.plugins.Surfaces().Index().Windows) != 1 {
		t.Fatalf("x did not leave the page open: %q", a.notice)
	}
	if record, err := a.jobRecord(id); err != nil || record.Status != "cancelled" {
		t.Fatalf("x did not stop the job: %q %+v %v", a.notice, record.Status, err)
	}
}

func readerText(a *App) string {
	if reader := a.inputReader(); reader != nil {
		return reader.Buffer.String()
	}
	return ""
}

// TestARunningCommandIsNamedByItsShortId says the eight characters a job is known by, not the key it has on disk.
func TestARunningCommandIsNamedByItsShortId(t *testing.T) {
	a := fixture(t)
	a.approve(proposal{Command: "sleep 30", Continue: true})
	id := a.proposal.launch.ID
	a.runApproved()
	drain(t, a)
	if !strings.Contains(a.notice, "command running · "+id[:8]+" · ") || strings.Contains(a.notice, id) {
		t.Fatalf("the notice names the job as %q", a.notice)
	}
	a.cancelJob(id)
	finishJobs(t, a)
}
