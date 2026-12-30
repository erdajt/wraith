package ui

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/erdajt/wraith/internal/plugin"
)

// written puts empty records into a folder, the first one written last.
func written(t *testing.T, ids ...string) string {
	t.Helper()
	root := t.TempDir()
	for age, id := range ids {
		path, when := filepath.Join(root, id+".json.gz"), time.Now().Add(-time.Duration(age)*time.Minute)
		if err := errors.Join(os.WriteFile(path, nil, 0o600), os.Chtimes(path, when, when)); err != nil {
			t.Fatal(err)
		}
	}
	return root
}

// TestAListingGoesFromTheNewestRecordOn over as many pages as it takes, also when records come and go meanwhile, and a
// page holds no more than a result may.
func TestAListingGoesFromTheNewestRecordOn(t *testing.T) {
	root := written(t, "c", "large", "a", "gone", "other", "b")
	store := &workspaceScanStore{}
	query := plugin.WorkspaceQuery{Owner: "owner", Lease: "lease", Options: plugin.WorkspaceOptions{Limit: 2}}
	var pages []string
	for range 4 {
		page, err := store.page(t.Context(), nil, query, root, "filter", func(id string) (any, error) {
			switch _, err := os.Stat(filepath.Join(root, id+".json.gz")); {
			case err != nil || id == "other":
				return nil, err
			case id == "large":
				return strings.Repeat("x", scanBytes), nil
			}
			return id, nil
		})
		if err != nil || len(page.Errors) != 0 || page.Complete != (page.Next == "") {
			t.Fatalf("%+v, %v", page, err)
		}
		said := fmt.Sprintf("%.4s", page.Items)
		if pages = append(pages, said); page.Complete {
			break
		}
		query.Options.Cursor = page.Next
		_ = os.Remove(filepath.Join(root, "gone.json.gz"))
		if err := os.WriteFile(filepath.Join(root, "late.json.gz"), nil, 0o600); err != nil {
			t.Fatal(err)
		}
	}
	if got := strings.Join(pages, " "); got != "[c] [xxxx] [a b]" {
		t.Fatal(got)
	}
}

// TestAListingLeftAloneMakesRoom for a new one, the oldest first, and one that is gone on with stays.
func TestAListingLeftAloneMakesRoom(t *testing.T) {
	root := written(t, "a", "b", "c")
	store := &workspaceScanStore{}
	query := plugin.WorkspaceQuery{Owner: "owner", Lease: "lease", Options: plugin.WorkspaceOptions{Limit: 1}}
	list := func(cursor string) (string, error) {
		query.Options.Cursor = cursor
		page, err := store.page(t.Context(), nil, query, root, "filter", func(id string) (any, error) { return id, nil })
		return page.Next, err
	}
	first, err := list("")
	second, _ := list("")
	for range 14 {
		_, _ = list("")
	}
	if first, err = list(first); err != nil {
		t.Fatal(err)
	}
	if _, err = list(""); err != nil {
		t.Fatalf("no room for a new listing: %v", err)
	}
	if _, err = list(second); err == nil || len(store.entries) != 16 {
		t.Fatalf("the oldest was kept: %v, %d", err, len(store.entries))
	}
	if _, err = list(first); err != nil {
		t.Fatalf("one in use was given up: %v", err)
	}
}

// TestWorkspaceScanInvalidation binds cursors to owners and filters, and uses each once.
func TestWorkspaceScanInvalidation(t *testing.T) {
	root := written(t, "a", "b")
	store := &workspaceScanStore{}
	t.Cleanup(func() { store.reconcile(nil, true) })
	query := plugin.WorkspaceQuery{Owner: "owner", Lease: "lease", Kind: "jobs.list", Options: plugin.WorkspaceOptions{Limit: 1}}
	examine := func(id string) (any, error) { return id, nil }
	page, err := store.page(t.Context(), nil, query, root, "filter", examine)
	if err != nil {
		t.Fatal(err)
	}
	query.Options.Cursor = page.Next
	foreign := query
	foreign.Owner = "other"
	if _, err := store.page(t.Context(), nil, foreign, root, "filter", examine); err == nil {
		t.Fatal("foreign cursor accepted")
	}
	if _, err := store.page(t.Context(), nil, query, root, "changed", examine); err == nil {
		t.Fatal("changed filter accepted")
	}
	if _, err := store.page(t.Context(), nil, query, root, "filter", examine); err != nil {
		t.Fatal(err)
	}
	if _, err := store.page(t.Context(), nil, query, root, "filter", examine); err == nil || len(store.entries) != 0 {
		t.Fatal("a used cursor was accepted")
	}
}

// TestWorkspaceScanCancellationCannotResurrectClosedIterator covers cancellation while a page is read.
func TestWorkspaceScanCancellationCannotResurrectClosedIterator(t *testing.T) {
	root := t.TempDir()
	if err := os.WriteFile(filepath.Join(root, "000000000000000000000000.json.gz"), nil, 0o600); err != nil {
		t.Fatal(err)
	}
	store := &workspaceScanStore{}
	ctx, cancel := context.WithCancel(t.Context())
	query := plugin.WorkspaceQuery{Options: plugin.WorkspaceOptions{Limit: 1}}
	_, err := store.page(ctx, nil, query, root, "filter", func(id string) (any, error) {
		cancel()
		store.reconcile(nil, true)
		return id, nil
	})
	if !errors.Is(err, context.Canceled) {
		t.Fatal(err)
	}
	if len(store.entries) != 0 {
		t.Fatal("closed iterator was restored")
	}
}

// TestWorkspaceSourceBudgetCancelsWaitingReaders bounds concurrent decompression independently of query count.
func TestWorkspaceSourceBudgetCancelsWaitingReaders(t *testing.T) {
	store := &workspaceScanStore{reads: make(chan struct{}, 2)}
	store.reads <- struct{}{}
	store.reads <- struct{}{}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if err := store.readSource(ctx, func() error { t.Fatal("cancelled reader acquired a source slot"); return nil }); !errors.Is(err, context.Canceled) {
		t.Fatalf("waiting source read = %v", err)
	}
	<-store.reads
	<-store.reads
	failure := errors.New("decode failed")
	if err := store.readSource(t.Context(), func() error { return failure }); !errors.Is(err, failure) || len(store.reads) != 0 {
		t.Fatalf("failed source read retained slot: %v", err)
	}
}

// TestWorkspaceCursorCancellationTracksLatestPage prevents stale queries from closing newer work.
func TestWorkspaceCursorCancellationTracksLatestPage(t *testing.T) {
	root := written(t, "a", "b", "c")
	store := &workspaceScanStore{}
	t.Cleanup(func() { store.reconcile(nil, true) })
	query := plugin.WorkspaceQuery{ID: "first", Owner: "owner", Lease: "lease", Options: plugin.WorkspaceOptions{Limit: 1}}
	read := func(id string) (any, error) { return id, nil }
	page, err := store.page(t.Context(), nil, query, root, "filter", read)
	if err != nil {
		t.Fatal(err)
	}
	query.ID, query.Options.Cursor = "second", page.Next
	page, err = store.page(t.Context(), nil, query, root, "filter", read)
	if err != nil {
		t.Fatal(err)
	}
	store.cancel(nil, "owner", "lease", "first")
	store.cancel(nil, "foreign", "lease", "second")
	if len(store.entries) != 1 {
		t.Fatal("old or foreign query cancelled the current continuation")
	}
	store.cancel(nil, "owner", "lease", "second")
	if len(store.entries) != 0 {
		t.Fatal("completed query retained its continuation")
	}
	query.Options.Cursor = page.Next
	if _, err := store.page(t.Context(), nil, query, root, "filter", read); err == nil {
		t.Fatal("cancelled continuation remained usable")
	}
}
