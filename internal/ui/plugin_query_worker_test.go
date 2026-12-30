package ui

import (
	"context"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/erdajt/wraith/internal/plugin"
	"github.com/erdajt/wraith/internal/runner"
	"github.com/erdajt/wraith/internal/session"
	"github.com/erdajt/wraith/internal/store"
)

// TestWorkspaceMessagePages retains explicit revisions and UTF-8 byte boundaries beyond snapshots.
func TestWorkspaceMessagePages(t *testing.T) {
	current := session.Session{ID: "0123456789abcdef01234567", Directory: t.TempDir()}
	for index := range 90 {
		current.Messages = append(current.Messages, session.Message{Role: "assistant", Content: "界 " + strings.Repeat("x", index)})
	}
	input := workspaceQueryInput{scans: &workspaceScanStore{}, session: current, directory: current.Directory, query: plugin.WorkspaceQuery{
		Kind: "sessions.messages", Options: plugin.WorkspaceOptions{From: 65, Limit: 10},
	}}
	result, err := input.run(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	page := result.(map[string]any)
	if len(page["items"].([]any)) != 10 || page["next"] != 75 || page["complete"] != false {
		t.Fatalf("message page = %#v", page)
	}
	input.query = plugin.WorkspaceQuery{Kind: "sessions.message", Options: plugin.WorkspaceOptions{Index: 65, Revision: page["revision"].(string), Limit: 4}}
	result, err = input.run(t.Context())
	if err != nil || result.(map[string]any)["text"] != "界 " || result.(map[string]any)["next"] != int64(4) {
		t.Fatalf("utf-8 page = %#v, %v", result, err)
	}
	input.query.Options.From = 1
	if _, err := input.run(t.Context()); err == nil {
		t.Fatal("partial utf-8 offset accepted")
	}
	input.query.Options.From = 0
	input.session.Messages = append(append([]session.Message{}, current.Messages...), session.Message{Role: "user", Content: "changed"})
	if _, err := input.run(t.Context()); err == nil || !strings.Contains(err.Error(), "stale_revision") {
		t.Fatalf("stale message page = %v", err)
	}
}

// TestWorkspaceStoredQueries checks saved-session directory guards and trusted hidden output reads.
func TestWorkspaceStoredQueries(t *testing.T) {
	root, directory := t.TempDir(), t.TempDir()
	input := workspaceQueryInput{
		scans: &workspaceScanStore{}, store: store.Store{Root: root}, history: runner.History{Root: filepath.Join(root, "commands")},
		session: session.Session{ID: "0123456789abcdef01234567", Directory: directory}, directory: directory,
	}
	other := session.Session{Version: 1, ID: "1123456789abcdef01234567", Directory: t.TempDir()}
	other.FileHistory = other.ID
	if err := input.store.Save(other); err != nil {
		t.Fatal(err)
	}
	input.query = plugin.WorkspaceQuery{Kind: "sessions.get", Options: plugin.WorkspaceOptions{ID: other.ID}}
	if _, err := input.run(t.Context()); err == nil || !strings.Contains(err.Error(), "wrong_directory") {
		t.Fatalf("foreign directory query = %v", err)
	}
	input.query.Options.Directory = other.Directory
	if result, err := input.run(t.Context()); err != nil {
		t.Fatalf("explicit trusted directory query: %v", err)
	} else if _, exists := result.(map[string]any)["file_history"]; exists {
		t.Fatal("private history reference reached the session query")
	}

	record := runner.Record{ID: "2123456789abcdef01234567", Session: input.session.ID, Directory: directory,
		Command: "printf private", Output: "secret.example\n", OutputHidden: true, Finished: time.Now()}
	if err := input.history.Save(record); err != nil {
		t.Fatal(err)
	}
	input.query = plugin.WorkspaceQuery{Kind: "jobs.output", Options: plugin.WorkspaceOptions{ID: record.ID}}
	result, err := input.run(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	page := result.(map[string]any)["page"].(session.OutputPage)
	if len(page.Lines) != 1 || page.Lines[0].Text != "secret.example" {
		t.Fatalf("hidden local output = %#v", page)
	}
	stored, err := input.history.Load(record.ID)
	if err != nil || stored.ShareOutput || !stored.OutputHidden {
		t.Fatalf("inspection changed native sharing: %#v, %v", stored, err)
	}
}

// TestWorkspaceQueryResponseBounds preserves structured failure without leaking oversized result data.
func TestWorkspaceQueryResponseBounds(t *testing.T) {
	query := plugin.WorkspaceQuery{ID: "query", Kind: "jobs.output"}
	result := workspaceQueryResult(query, map[string]any{"body": strings.Repeat("x", 256<<10)}, nil)
	if result["ok"] != false || result["result"] != nil || result["error"].(map[string]any)["code"] != "limit" {
		t.Fatalf("oversized result = %#v", result)
	}
	result = workspaceQueryResult(query, nil, context.Canceled)
	if result["error"].(map[string]any)["code"] != "cancelled" {
		t.Fatalf("cancelled result = %#v", result)
	}
}

// TestWorkspaceQueriesFollowSessionOwnershipAcrossCommandDirectories preserves approved working directories.
func TestWorkspaceQueriesFollowSessionOwnershipAcrossCommandDirectories(t *testing.T) {
	root, directory := t.TempDir(), t.TempDir()
	input := workspaceQueryInput{
		store: store.Store{Root: root}, history: runner.History{Root: filepath.Join(root, "commands")},
		session: session.Session{ID: "0123456789abcdef01234567", Directory: directory}, directory: directory,
		scans: &workspaceScanStore{},
	}
	t.Cleanup(func() { input.scans.reconcile(nil, true) })
	record := runner.Record{ID: "1123456789abcdef01234567", Session: input.session.ID, Directory: t.TempDir(), Command: "printf ok", Output: "ok\n", Finished: time.Now()}
	if err := input.history.Save(record); err != nil {
		t.Fatal(err)
	}
	other := runner.Record{ID: "2123456789abcdef01234567", Session: "3123456789abcdef01234567", Directory: t.TempDir(), Command: "printf other", Finished: time.Now()}
	if err := input.history.Save(other); err != nil {
		t.Fatal(err)
	}
	for all, count := range map[bool]int{false: 1, true: 2} {
		input.query = plugin.WorkspaceQuery{Kind: "jobs.list", Options: plugin.WorkspaceOptions{All: all}}
		if result, err := input.run(t.Context()); err != nil || len(result.(map[string]any)["page"].(workspaceScanPage).Items) != count {
			t.Fatalf("all %v: %+v, %v", all, result, err)
		}
	}
	for _, kind := range []string{"jobs.get", "jobs.output"} {
		input.query = plugin.WorkspaceQuery{Kind: kind, Options: plugin.WorkspaceOptions{ID: record.ID}}
		if _, err := input.run(t.Context()); err != nil {
			t.Fatalf("own-session %s rejected different command cwd: %v", kind, err)
		}
	}
	input.query = plugin.WorkspaceQuery{Kind: "jobs.list"}
	result, err := input.run(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	page := result.(map[string]any)["page"].(workspaceScanPage)
	if len(page.Items) != 1 {
		t.Fatalf("own-session job missing from catalog: %#v", page)
	}
	input.query.Options.Directory = directory
	result, err = input.run(t.Context())
	if err != nil || len(result.(map[string]any)["page"].(workspaceScanPage).Items) != 0 {
		t.Fatalf("explicit directory scope ignored: %#v, %v", result, err)
	}
}

// TestWorkspaceOversizedProjectionDoesNotEscapeSourceSlot rejects large metadata before retaining a reply.
func TestWorkspaceOversizedProjectionDoesNotEscapeSourceSlot(t *testing.T) {
	directory := t.TempDir()
	input := workspaceQueryInput{scans: &workspaceScanStore{}, directory: directory,
		session: session.Session{Directory: directory, Title: strings.Repeat("x", 256<<10)},
		query:   plugin.WorkspaceQuery{Kind: "sessions.get"}}
	result, err := input.run(t.Context())
	if err == nil || result != nil || !strings.Contains(err.Error(), "256 kib") || len(input.scans.reads) != 0 {
		t.Fatalf("oversized projection escaped source slot: %T, %v", result, err)
	}
}

// TestStartedSessionsAreListedOnlyUnderTheirParent keeps conversations started by another out of the default catalog.
func TestStartedSessionsAreListedOnlyUnderTheirParent(t *testing.T) {
	root, directory := t.TempDir(), t.TempDir()
	saved := store.Store{Root: root}
	own := session.Session{Version: 1, ID: "0123456789abcdef01234567", Directory: directory}
	started := session.Session{Version: 1, ID: "1123456789abcdef01234567", Directory: directory, Parent: own.ID, Label: "scout"}
	for _, s := range []session.Session{own, started} {
		if err := saved.Save(s); err != nil {
			t.Fatal(err)
		}
	}
	input := workspaceQueryInput{store: saved, session: own, directory: directory, scans: &workspaceScanStore{}}
	t.Cleanup(func() { input.scans.reconcile(nil, true) })
	listed := func(parent string) []any {
		input.query = plugin.WorkspaceQuery{Kind: "sessions.list", Options: plugin.WorkspaceOptions{Session: parent}}
		result, err := input.run(t.Context())
		if err != nil {
			t.Fatal(err)
		}
		return append(result.(map[string]any)["active"].([]any), result.(map[string]any)["page"].(workspaceScanPage).Items...)
	}
	for _, item := range listed("") {
		if item.(map[string]any)["id"] == started.ID {
			t.Fatal("a started conversation appeared among the user's own")
		}
	}
	under := listed(own.ID)
	if len(under) != 1 || under[0].(map[string]any)["id"] != started.ID || under[0].(map[string]any)["label"] != "scout" {
		t.Fatalf("the parent's started conversations were not listed: %#v", under)
	}
	if list, err := saved.ListDirectory(directory); err != nil || len(list) != 1 || list[0].ID != own.ID {
		t.Fatalf("a started conversation appeared among the saved chats: %v %v", list, err)
	}
}
