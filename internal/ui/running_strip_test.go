package ui

import (
	"strings"
	"testing"
	"time"

	"github.com/charmbracelet/x/ansi"

	"github.com/erdajt/wraith/internal/plugin"
	"github.com/erdajt/wraith/internal/runner"
	"github.com/erdajt/wraith/internal/session"
	"github.com/erdajt/wraith/internal/store"
)

// TestActivityStripSitsAboveThePromptAndTakesItsRowsFromTheConversation draws an extension's strip between the
// conversation and the prompt, and gives the rows back when the strip goes.
func TestActivityStripSitsAboveThePromptAndTakesItsRowsFromTheConversation(t *testing.T) {
	a := fixture(t)
	a.width, a.height, a.focus = 100, 40, "chat"
	body, top := a.bodyHeight(), a.geometry().prompt.y
	a.surfaceRegions = map[string]plugin.SurfaceRegion{"r": {ID: "r", Slot: "activity", Order: 1, Lines: []string{"scan the lab · 12s", "└ $ nmap -sV 10.0.0.5"}}}
	if a.bodyHeight() != body-2 || a.geometry().prompt.y != top || a.geometry().activityRows != 2 {
		t.Fatalf("the strip did not take two rows from the conversation: body %d was %d, prompt %d was %d", a.bodyHeight(), body, a.geometry().prompt.y, top)
	}
	rows := strings.Split(ansi.Strip(a.View()), "\n")
	if !strings.HasPrefix(rows[a.geometry().activityRow], " scan the lab · 12s") || !strings.HasPrefix(rows[a.geometry().activityRow+1], " └ $ nmap -sV 10.0.0.5") || a.geometry().chromeTop != a.geometry().activityRow+2 || top != a.height-3 {
		t.Fatalf("the strip is not drawn just above the prompt:\n%s", strings.Join(rows[top-3:top+1], "\n"))
	}
	a.height, a.Config.Appearance.PromptMaxLines = 18, 9
	a.Prompt.Set(strings.Repeat("line\n", 9))
	if a.geometry().activityRows != 0 || a.bodyHeight() != 5 {
		t.Fatalf("a short screen did not keep the conversation's rows: strip %d body %d", a.geometry().activityRows, a.bodyHeight())
	}
	a.height, a.surfaceRegions = 40, nil
	a.Prompt.Set("")
	if a.bodyHeight() != body {
		t.Fatal("the conversation did not get its rows back")
	}
}

// TestJobsTellAnExtensionWhatTheyAreCalledAndWhoWaits gives a job listing the title, the label drawn on screen
// and whether a turn is waiting on the job.
func TestJobsTellAnExtensionWhatTheyAreCalledAndWhoWaits(t *testing.T) {
	root, directory := t.TempDir(), t.TempDir()
	id := "0123456789abcdef01234567"
	titled := runner.Record{ID: "1123456789abcdef01234567", Session: id, Directory: directory, Command: "nmap -sV 10.0.0.5", Title: "scan the lab", Started: time.Now()}
	tool := runner.Record{ID: "2123456789abcdef01234567", Session: id, Directory: directory, Command: `agent {"description":"check ports","prompt":"look"}`, Source: "extension:agent", Started: time.Now()}
	input := workspaceQueryInput{
		store: store.Store{Root: root}, history: runner.History{Root: root + "/commands"},
		session: session.Session{ID: id, Directory: directory}, directory: directory, scans: &workspaceScanStore{},
		jobs: []runner.Job{{Record: titled}, {Record: tool}}, waiting: map[string]bool{titled.ID: true},
		query: plugin.WorkspaceQuery{Kind: "jobs.list"},
	}
	t.Cleanup(func() { input.scans.reconcile(nil, true) })
	result, err := input.run(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	found := map[string]map[string]any{}
	for _, item := range result.(map[string]any)["active"].([]any) {
		job := item.(map[string]any)
		found[job["id"].(string)] = job
	}
	if job := found[titled.ID]; job["title"] != "scan the lab" || job["label"] != "scan the lab" || job["waiting"] != true || job["tool"] != "" {
		t.Fatalf("titled command: %#v", job)
	}
	if job := found[tool.ID]; job["label"] != "agent · check ports" || job["tool"] != "agent" || job["waiting"] != false {
		t.Fatalf("tool call: %#v", job)
	}
}
