package ui

import (
	"context"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/erdajt/wraith/internal/runner"
	"github.com/erdajt/wraith/internal/session"
)

func reopenedCapture(t *testing.T) (*App, session.FileHistory, string) {
	t.Helper()
	a, history := historyRecoveryFixture(t, "withheld-result-sentinel")
	resolved, err := a.history().Run(t.Context(), runner.Record{ID: session.ID(), Session: a.Session.ID, Directory: a.Directory, Shell: "/bin/sh", Command: "printf resolved-result-sentinel", Agent: true, ShareOutput: true}, nil)
	if err != nil || resolved.ExitCode != 0 {
		t.Fatalf("resolved command: %v", err)
	}
	saved, err := a.Store.Load(a.Session.ID)
	if err != nil {
		t.Fatal(err)
	}
	a.Close()
	t.Chdir(a.Directory)
	a, err = New(a.Config, a.Paths, saved, false)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(a.Close)
	return a, history, resolved.ID
}

func TestRecoveredEvidenceWaitsThroughPromptUntilNativeRecovery(t *testing.T) {
	a, history, resolved := reopenedCapture(t)
	id := history.Records[0].Action
	before, err := pinnedFileImage(history.Records[1].Path)
	if err != nil {
		t.Fatal(err)
	}
	seen := modelCalls(a, func(string) string { return "noted" })
	if candidate, _, _ := a.pendingEvidence(); len(candidate.DeliveredRuns) != 0 {
		t.Fatal("reopened evidence bypassed history inspection")
	}
	a.Prompt.Set("continue after reopening")
	a.submit()
	admitted(t, a, a.conversation)
	if !strings.Contains(a.notice, "/file-recovery") {
		t.Fatal("accepted prompt hid the withheld command's recovery action")
	}
	drain(t, a)
	if len(seen) != 1 {
		t.Fatalf("expected one prompt request, got %d: %s", len(seen), a.notice)
	}
	first := <-seen
	if !strings.Contains(first, "continue after reopening") || !strings.Contains(first, "resolved-result-sentinel") || strings.Contains(first, "withheld-result-sentinel") || strings.Contains(first, id[:8]) {
		t.Fatal("first prompt request lost resolved evidence or exposed unresolved evidence")
	}
	saved, err := a.Store.Load(a.Session.ID)
	if err != nil || !slices.Equal(saved.DeliveredRuns, []string{resolved}) || !a.recoveredRuns[id] {
		t.Fatalf("accepted prompt marked the unresolved command delivered: %v", err)
	}

	a.runCommand("file-recovery")
	pump(t, a, "native recovery inspection", func() bool { return a.historyWork == nil })
	if a.popup == nil || a.popup.Kind != "history-recovery" || len(a.popup.Items) != 1 {
		t.Fatal("public recovery command did not expose the unresolved action")
	}
	a.menuKey(tea.KeyMsg{Type: tea.KeyEnter})
	if a.popup == nil || a.popup.Kind != "capture-adoption" {
		t.Fatal("recovery skipped its explicit confirmation")
	}
	a.menuKey(tea.KeyMsg{Type: tea.KeyEnter})
	pump(t, a, "adoption and refreshed readiness", func() bool { return a.historyWork == nil })
	a.menuKey(tea.KeyMsg{Type: tea.KeyEsc})
	a.advance()
	drain(t, a)
	if len(seen) != 1 || !strings.Contains(<-seen, "withheld-result-sentinel") {
		t.Fatal("resolved command did not reach its owed continuation once")
	}
	saved, err = a.Store.Load(a.Session.ID)
	after, readErr := pinnedFileImage(history.Records[1].Path)
	results := 0
	for _, message := range saved.Messages {
		if message.Evidence != nil && message.Evidence.ID == id {
			results++
		}
	}
	if err != nil || readErr != nil || after.State != before.State || results != 1 || len(saved.DeliveredRuns) != 2 || !slices.Contains(saved.DeliveredRuns, id) || len(a.recoveredRuns) != 0 {
		t.Fatalf("recovery rewrote a file or lost durable delivery identity: %v/%v", err, readErr)
	}
	a.reconcileJobs()
	a.deliverRuns()
	drain(t, a)
	if len(seen) != 0 || len(a.pendingRuns) != 0 {
		t.Fatal("reconciliation repeated a recovered result")
	}
}

func TestFailedReadinessWaitsForExplicitRetry(t *testing.T) {
	a, history, resolved := reopenedCapture(t)
	a.loading = true
	seen := modelCalls(a, func(string) string { return "unexpected" })
	a.Prompt.Set("keep this draft")
	before := a.Session.Clone()
	path := filepath.Join(a.Store.Root, "file-history", history.Root+".json.gz")
	if err := os.WriteFile(path, []byte("broken history"), 0600); err != nil {
		t.Fatal(err)
	}
	a.advance()
	pump(t, a, "failed readiness", func() bool { return a.historyWork == nil })
	if a.readiness == nil || !a.readiness.failed || !strings.Contains(a.notice, "/retry") || strings.Contains(a.notice, a.Store.Root) {
		t.Fatal("failed inspection did not retain controlled retry state")
	}
	failed := a.readiness
	if err := a.Store.SaveFileHistory(history); err != nil {
		t.Fatal(err)
	}
	for range 3 {
		a.Update(tick(time.Now()))
	}
	if a.historyWork != nil || a.readiness != failed || !reflect.DeepEqual(a.Session, before) || a.Prompt.String() != "keep this draft" || len(seen) != 0 {
		t.Fatal("timer retried failed inspection or changed accepted state")
	}
	a.runCommand("retry")
	pump(t, a, "explicit inspection retry", func() bool { return a.historyWork == nil })
	a.loading = false
	a.advance()
	saved, err := a.Store.Load(a.Session.ID)
	if err != nil || a.readiness == failed || a.readiness.failed || !slices.Equal(saved.DeliveredRuns, []string{resolved}) || !a.recoveredRuns[history.Records[0].Action] || len(seen) != 0 {
		t.Fatalf("explicit inspection retry lost the per-command delivery boundary: %v", err)
	}
}

func TestReadinessResultCannotPublishAcrossSameSessionResume(t *testing.T) {
	a, _, _ := reopenedCapture(t)
	a.reading, a.loading = true, true
	a.advance()
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	ready, err := captureReady(ctx, a)
	if err != nil {
		t.Fatal(err)
	}
	a.resume(a.Session.ID)
	a.Prompt.Set("replacement draft")
	a.notice = "replacement notice"
	a.finishHistory(ready)
	next := a.historyWork
	if next == nil || next == ready.operation || next.readiness == nil || next.readiness.known || a.notice != "replacement notice" || a.Prompt.String() != "replacement draft" {
		t.Fatal("old readiness authorized or repainted the replacement")
	}
	a.finishHistory(ready)
	if a.historyWork != next {
		t.Fatal("duplicate old notification cleared the replacement reader")
	}
	ready, err = captureReady(ctx, a)
	if err != nil {
		t.Fatal(err)
	}
	a.finishHistory(ready)
	if a.historyWork != nil || !a.readinessCurrent(a.readiness) || !a.readiness.known || a.readiness.failed || len(a.Session.DeliveredRuns) != 0 || a.Prompt.String() != "replacement draft" {
		t.Fatal("fresh replacement inspection failed or delivered while loading")
	}
}
