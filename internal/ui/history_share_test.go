package ui

import (
	"context"
	"io"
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

func privateShareCommand(t *testing.T, a *App) runner.Record {
	t.Helper()
	record, err := a.history().Run(t.Context(), runner.Record{ID: session.ID(), Session: a.Session.ID, Directory: a.Directory, Shell: "/bin/sh", Command: "printf private-share-result", OutputHidden: true}, nil)
	if err != nil || record.ExitCode != 0 {
		t.Fatalf("actual private command: %v", err)
	}
	if err := a.Store.Save(a.Session); err != nil {
		t.Fatal(err)
	}
	return record
}

func TestForeignShareWaitsForOriginalRecovery(t *testing.T) {
	a, history := historyRecoveryFixture(t, "withheld-share-result")
	record, err := a.history().Load(history.Records[0].Action)
	if err != nil {
		t.Fatal(err)
	}
	record.ShareOutput, record.OutputHidden, record.Agent, record.Notify = false, true, false, false
	if err := a.history().Save(record); err != nil {
		t.Fatal(err)
	}
	resolved := privateShareCommand(t, a)
	before, err := pinnedFileImage(history.Records[1].Path)
	if err != nil {
		t.Fatal(err)
	}
	a.runCommand("clear")
	a.Session.Named = true
	target := a.Session.ID
	seen := modelCalls(a, func(string) string { return "noted" })
	a.showRun(record, record.Output)
	viewer := a.popup
	a.menuKey(key(a.Config.Keys["output_share"]))
	pump(t, a, "foreign history inspection", func() bool { return a.historyWork == nil })
	stored, err := a.history().Load(record.ID)
	if err != nil || stored.ShareOutput || !stored.OutputHidden || len(a.Session.Messages) != 0 || len(a.Session.SharedRuns) != 0 || len(a.Session.DeliveredRuns) != 0 || len(seen) != 0 || a.popup != viewer || !strings.Contains(a.notice, "/file-recovery") || !strings.Contains(a.notice, record.Session[:8]) {
		t.Fatalf("unresolved foreign command reached its destination: %v", err)
	}

	a.showRun(resolved, resolved.Output)
	a.menuKey(key(a.Config.Keys["output_share"]))
	pump(t, a, "resolved peer sharing", func() bool { return a.historyWork == nil })
	saved, err := a.Store.Load(target)
	if err != nil || !slices.Equal(saved.SharedRuns, []string{resolved.ID}) || len(seen) != 0 {
		t.Fatalf("unrelated unresolved capture blocked the resolved command: %v", err)
	}
	a.resume(record.Session)
	a.runCommand("file-recovery")
	pump(t, a, "source recovery inspection", func() bool { return a.historyWork == nil })
	a.menuKey(tea.KeyMsg{Type: tea.KeyEnter})
	if a.popup == nil || a.popup.Kind != "capture-adoption" {
		t.Fatal("source recovery skipped confirmation")
	}
	a.menuKey(tea.KeyMsg{Type: tea.KeyEnter})
	pump(t, a, "source adoption", func() bool { return a.historyWork == nil })
	a.resume(target)
	seen = modelCalls(a, func(string) string { return "noted" })
	a.loading = false
	a.showRun(record, record.Output)
	a.menuKey(key(a.Config.Keys["output_share"]))
	drain(t, a)
	if len(seen) != 1 || !strings.Contains(<-seen, "withheld-share-result") {
		t.Fatalf("recovered foreign result did not reach exactly one request: %s", a.notice)
	}
	saved, err = a.Store.Load(target)
	stored, recordErr := a.history().Load(record.ID)
	after, fileErr := pinnedFileImage(history.Records[1].Path)
	if err != nil || recordErr != nil || fileErr != nil || !stored.ShareOutput || stored.OutputHidden || after.State != before.State || len(saved.SharedRuns) != 2 || !slices.Contains(saved.SharedRuns, record.ID) || len(saved.DeliveredRuns) != 2 {
		t.Fatalf("foreign sharing lost persistence or rewrote the adopted file: %v/%v/%v", err, recordErr, fileErr)
	}
	a.shareRun(record)
	drain(t, a)
	saved, err = a.Store.Load(target)
	results := 0
	for _, message := range saved.Messages {
		if message.Evidence != nil && message.Evidence.ID == record.ID {
			results++
		}
	}
	if err != nil || results != 1 || len(seen) != 0 {
		t.Fatalf("explicit sharing duplicated the request or durable evidence: %v", err)
	}
}

func TestShareInspectionCannotPublishAfterReplacement(t *testing.T) {
	for _, change := range []string{"destination", "source", "record"} {
		t.Run(change, func(t *testing.T) {
			a := fixture(t)
			record := privateShareCommand(t, a)
			seen := modelCalls(a, func(string) string { return "```wraith-run\n{\"command\":\"printf held\",\"reason\":\"inspect\"}\n```" })
			destination := a.conversation
			if change == "source" {
				destination = begin(t, a, conversationSpec{Prompt: "wait for approval", Label: "share destination"})
				pump(t, a, "child approval", func() bool { return destination.held != nil })
				if len(seen) != 1 {
					t.Fatal("child did not make its actual request")
				}
				<-seen
			}
			a.loading = true
			a.within(destination, func() tea.Cmd { return a.shareRun(record) })
			ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
			defer cancel()
			ready, err := captureReady(ctx, a)
			if err != nil {
				t.Fatal(err)
			}
			if change == "record" {
				changed := record
				changed.Output = "replacement output"
				if err := a.history().Save(changed); err != nil {
					t.Fatal(err)
				}
			} else {
				a.resume(a.Session.ID)
			}
			a.notice = "replacement notice"
			a.Prompt.Set("replacement draft")
			before := destination.Session.Clone()
			a.finishHistory(ready)
			a.finishHistory(ready)
			stored, err := a.history().Load(record.ID)
			if err != nil || stored.ShareOutput || !stored.OutputHidden || !reflect.DeepEqual(destination.Session, before) || len(seen) != 0 || a.Prompt.String() != "replacement draft" || change != "record" && a.notice != "replacement notice" {
				t.Fatalf("stale share changed permission, conversation or replacement UI: %v", err)
			}
		})
	}
}

func TestShareRequiresReadableDormantSource(t *testing.T) {
	for _, damage := range []string{"missing", "corrupt"} {
		t.Run(damage, func(t *testing.T) {
			a := fixture(t)
			record := privateShareCommand(t, a)
			source := a.Session.Clone()
			a.runCommand("clear")
			a.loading = true
			path := filepath.Join(a.Store.Root, "sessions", source.ID+".json.gz")
			var err error
			if damage == "missing" {
				err = os.Remove(path)
			} else {
				err = os.WriteFile(path, []byte("corrupt"), 0600)
			}
			if err != nil {
				t.Fatal(err)
			}
			seen := modelCalls(a, func(string) string { return "unexpected" })
			a.showRun(record, record.Output)
			a.menuKey(key(a.Config.Keys["output_share"]))
			pump(t, a, "unreadable original source", func() bool { return a.historyWork == nil })
			failed := a.sharing
			stored, err := a.history().Load(record.ID)
			if err != nil || failed == nil || !failed.failed || stored.ShareOutput || len(a.Session.Messages) != 0 || len(seen) != 0 || strings.Contains(a.notice, a.Store.Root) {
				t.Fatalf("unverified source allowed sharing or exposed its path: %v", err)
			}
			if err := a.Store.Save(source); err != nil {
				t.Fatal(err)
			}
			a.Update(tick(time.Now()))
			if a.historyWork != nil || len(a.Session.SharedRuns) != 0 {
				t.Fatal("failed share retried without an explicit action")
			}
			a.runCommand("retry")
			pump(t, a, "explicit sharing retry", func() bool { return a.historyWork == nil })
			saved, err := a.Store.Load(a.Session.ID)
			if err != nil || !slices.Equal(saved.SharedRuns, []string{record.ID}) || len(seen) != 0 {
				t.Fatalf("explicit retry did not save only the requested evidence: %v", err)
			}
		})
	}
}

func TestShareRemainsReachableAfterDestinationSaveFailure(t *testing.T) {
	a := fixture(t)
	record := privateShareCommand(t, a)
	a.runCommand("clear")
	a.loading = true
	seen := modelCalls(a, func(string) string { return "unexpected" })
	a.showRun(record, record.Output)
	a.menuKey(key(a.Config.Keys["output_share"]))
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	ready, err := captureReady(ctx, a)
	if err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(a.Store.Root, "sessions", a.Session.ID+".json.gz")
	if err := os.Remove(path); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(path, 0700); err != nil {
		t.Fatal(err)
	}
	a.finishHistory(ready)
	stored, err := a.history().Load(record.ID)
	if err != nil || !stored.ShareOutput || stored.OutputHidden || a.sharing != nil || len(a.Session.SharedRuns) != 0 || len(a.Session.Messages) != 0 || len(seen) != 0 || !strings.Contains(a.notice, "share again") {
		t.Fatalf("partial publication lost its explicit recovery path: %v", err)
	}
	if err := os.Remove(path); err != nil {
		t.Fatal(err)
	}
	a.openOutput(record.ID, "")
	if a.popup == nil || !strings.Contains(a.View(), "share to agent") {
		t.Fatal("saved permission hid the share action from the refreshed output viewer")
	}
	a.menuKey(key(a.Config.Keys["output_share"]))
	pump(t, a, "fresh share after partial save", func() bool { return a.historyWork == nil })
	saved, err := a.Store.Load(a.Session.ID)
	if err != nil || !slices.Equal(saved.SharedRuns, []string{record.ID}) || !slices.Equal(saved.DeliveredRuns, []string{record.ID}) || len(saved.Messages) != 1 || !strings.Contains(saved.Messages[0].Content, record.Output) || len(seen) != 0 {
		t.Fatalf("fresh explicit share failed or duplicated evidence: %v", err)
	}
	a.openOutput(record.ID, "")
	if strings.Contains(a.View(), "share to agent") {
		t.Fatal("durably shared result still advertises sharing")
	}
}

func TestShareUsesFailedManagerResultOnlyWhenRecordIsMissing(t *testing.T) {
	for _, damaged := range []bool{false, true} {
		t.Run(map[bool]string{false: "missing", true: "corrupt"}[damaged], func(t *testing.T) {
			a := fixture(t)
			a.loading = true
			seen := modelCalls(a, func(string) string { return "unexpected" })
			record := runner.Record{ID: session.ID(), Session: a.Session.ID, Command: "extension output", OutputHidden: true}
			release := make(chan struct{})
			err := a.jobs.StartTask(t.Context(), record, 5*time.Second, func(ctx context.Context, out io.Writer) error {
				select {
				case <-ctx.Done():
					return ctx.Err()
				case <-release:
					_, err := io.WriteString(out, "failed-save-output")
					return err
				}
			})
			if err != nil {
				t.Fatal(err)
			}
			path := filepath.Join(a.history().Root, record.ID+".json.gz")
			if err := os.Remove(path); err != nil {
				t.Fatal(err)
			}
			if err := os.Mkdir(path, 0700); err != nil {
				t.Fatal(err)
			}
			close(release)
			ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
			defer cancel()
			for {
				jobs := a.jobs.Snapshot()
				if len(jobs) == 1 && !jobs[0].Record.Finished.IsZero() {
					if jobs[0].Err == nil || jobs[0].Record.Output != "failed-save-output" {
						t.Fatal("real command did not retain its failed persistence outcome")
					}
					record = jobs[0].Record
					break
				}
				select {
				case <-ctx.Done():
					t.Fatal(ctx.Err())
				case <-a.jobs.Updates:
				}
			}
			if err := os.Remove(path); err != nil {
				t.Fatal(err)
			}
			if damaged {
				if err := os.WriteFile(path, []byte("corrupt"), 0600); err != nil {
					t.Fatal(err)
				}
			}
			a.showRun(record, record.Output)
			a.menuKey(key(a.Config.Keys["output_share"]))
			ready, err := captureReady(ctx, a)
			if err != nil {
				t.Fatal(err)
			}
			a.finishHistory(ready)
			if len(seen) != 0 {
				t.Fatal("sharing restarted the loading model")
			}
			if damaged {
				stored, err := os.ReadFile(path)
				if err != nil || string(stored) != "corrupt" || a.sharing == nil || !a.sharing.failed || len(a.Session.Messages) != 0 {
					t.Fatal("failed Manager result replaced existing corrupt history")
				}
				return
			}
			stored, err := a.history().Load(record.ID)
			saved, saveErr := a.Store.Load(a.Session.ID)
			if err != nil || saveErr != nil || !stored.ShareOutput || stored.Output != record.Output || !slices.Equal(saved.SharedRuns, []string{record.ID}) || len(saved.Messages) != 1 {
				t.Fatalf("missing record could not be recovered from the exact finished Manager result: %v/%v", err, saveErr)
			}
		})
	}
}

func TestDeferredShareCannotFollowAcceptedClear(t *testing.T) {
	a := fixture(t)
	record := privateShareCommand(t, a)
	seen := modelCalls(a, func(string) string { return "unexpected" })
	a.busy, a.partial = true, session.Message{Role: "assistant", Content: "unfinished"}
	a.runCommand("clear")
	a.shareRun(record)
	if a.sharing == nil || len(a.deferred) != 2 {
		t.Fatal("sharing was not accepted behind the conversation replacement")
	}
	a.Update(streamMsg{owner: a.conversation, Serial: a.streamSerial, Final: true, Err: context.Canceled})
	a.Update(tick(time.Now()))
	stored, err := a.history().Load(record.ID)
	if err != nil || a.Session.ID == record.Session || a.sharing != nil || a.historyWork != nil || stored.ShareOutput || len(a.Session.Messages) != 0 || len(seen) != 0 {
		t.Fatalf("deferred sharing followed an accepted replacement: %v", err)
	}
}

func TestFailedShareRetiresWhenItsSourceLeaves(t *testing.T) {
	a := fixture(t)
	seen := modelCalls(a, func(string) string { return "```wraith-run\n{\"command\":\"printf held\",\"reason\":\"inspect\"}\n```" })
	source := begin(t, a, conversationSpec{Prompt: "wait for approval", Label: "share source"})
	pump(t, a, "source approval", func() bool { return source.held != nil })
	if len(seen) != 1 {
		t.Fatal("source did not issue its actual request")
	}
	<-seen
	record, err := a.history().Run(t.Context(), runner.Record{ID: session.ID(), Session: source.Session.ID, Directory: a.Directory, Shell: "/bin/sh", Command: "printf removed-source-output", OutputHidden: true}, nil)
	if err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(a.Store.Root, "file-history", a.Session.ID+".json.gz")
	if err := os.WriteFile(path, []byte("corrupt"), 0600); err != nil {
		t.Fatal(err)
	}
	a.shareRun(record)
	pump(t, a, "failed live source inspection", func() bool { return a.historyWork == nil })
	if a.sharing == nil || !a.sharing.failed {
		t.Fatal("actual failed sharing receipt was not retained")
	}
	a.stopConversation(source, "stopped")
	ended(t, a, source)
	if a.conversationOf(source.Session.ID) != nil {
		t.Fatal("source did not leave the workspace")
	}
	a.runCommand("retry")
	stored, err := a.history().Load(record.ID)
	if err != nil || a.sharing != nil || a.historyWork != nil || stored.ShareOutput || len(a.Session.SharedRuns) != 0 || len(seen) != 0 || !strings.Contains(a.notice, "share again") {
		t.Fatalf("stale failed receipt retained retry authority: %v", err)
	}
}
