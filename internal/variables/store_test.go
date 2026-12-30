package variables

import (
	"crypto/sha256"
	"encoding/hex"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestStoreScopesRotationsAndExternalChanges(t *testing.T) {
	t.Parallel()
	s := Store{Root: t.TempDir()}
	dir := t.TempDir()
	global, err := s.Load(dir, Global)
	if err != nil {
		t.Fatal(err)
	}

	if _, err := s.Save(dir, Global, global.Revision, "TARGET=global.test"); err != nil {
		t.Fatal(err)
	}

	local, err := s.Load(dir, Directory)
	if err != nil {
		t.Fatal(err)
	}

	if _, err := s.Save(dir, Directory, local.Revision, "TARGET=local.test"); err != nil {
		t.Fatal(err)
	}

	local, err = s.Load(dir, Directory)
	if err != nil || local.Snapshot.values["TARGET"] != "local.test" {
		t.Fatalf("override: %v", err)
	}

	if err := os.WriteFile(s.Path(dir, Directory), []byte("TARGET=rotated.test"), 0600); err != nil {
		t.Fatal(err)
	}

	reloaded, err := s.Load(dir, Directory)
	if err != nil {
		t.Fatal(err)
	}

	if got := reloaded.Snapshot.Redact("global.test local.test rotated.test"); got != "wraith::TARGET wraith::TARGET wraith::TARGET" {
		t.Fatal(got)
	}

	if _, err := s.Save(dir, Directory, local.Revision, "TARGET=stale.test"); err == nil {
		t.Fatal("stale editor overwrote changed file")
	}

	other, err := s.Load(t.TempDir(), Directory)
	if err != nil || other.Snapshot.values["TARGET"] != "global.test" {
		t.Fatalf("scope leaked: %v", err)
	}

	info, err := os.Stat(filepath.Join(s.Root, "state.json"))
	if err != nil || info.Mode().Perm() != 0600 {
		t.Fatalf("journal permissions: %v", err)
	}
}

func TestStoreRejectsCorruptionAndRetainsOriginalOnInvalidEdit(t *testing.T) {
	t.Parallel()
	s := Store{Root: t.TempDir()}
	dir := t.TempDir()
	state, err := s.Load(dir, Directory)
	if err != nil {
		t.Fatal(err)
	}

	state, err = s.Save(dir, Directory, state.Revision, "TARGET=private.test")
	if err != nil {
		t.Fatal(err)
	}

	if _, err := s.Save(dir, Directory, state.Revision, "TARGET=\"private.test"); err == nil || strings.Contains(err.Error(), "private.test") {
		t.Fatalf("invalid edit: %v", err)
	}

	if err := os.Remove(filepath.Join(s.Root, "state.json")); err != nil {
		t.Fatal(err)
	}

	if _, err := s.Load(dir, Directory); err == nil {
		t.Fatal("missing accepted snapshot was ignored")
	}
}

func TestConcurrentVariableSavesRejectStaleRevisions(t *testing.T) {
	t.Parallel()
	s := Store{Root: t.TempDir()}
	dir := t.TempDir()
	state, err := s.Load(dir, Directory)
	if err != nil {
		t.Fatal(err)
	}

	start := make(chan struct{})
	results := make(chan error, 2)

	for _, text := range []string{"TARGET=one.test", "TARGET=two.test"} {
		go func() { <-start; _, err := s.Save(dir, Directory, state.Revision, text); results <- err }()
	}

	close(start)
	first, second := <-results, <-results
	if (first == nil) == (second == nil) {
		t.Fatalf("expected one accepted edit, got %v and %v", first, second)
	}
}

func TestFirstAcceptedValueRemainsRedactedAcrossDirectories(t *testing.T) {
	t.Parallel()
	s := Store{Root: t.TempDir()}
	dir := t.TempDir()
	state, err := s.Load(dir, Directory)
	if err != nil {
		t.Fatal(err)
	}

	if _, err := s.Save(dir, Directory, state.Revision, "TARGET=private.test"); err != nil {
		t.Fatal(err)
	}

	other, err := s.Load(t.TempDir(), Directory)
	if err != nil {
		t.Fatal(err)
	}

	if strings.Contains(other.Snapshot.Redact("private.test"), "private.test") {
		t.Fatal("accepted value disappeared from privacy snapshot")
	}
}

func TestMalformedExternalEditCanBeRepairedWithoutLosingHistory(t *testing.T) {
	t.Parallel()
	store := Store{Root: t.TempDir()}
	directory := t.TempDir()
	initial, err := store.Load(directory, Directory)
	if err != nil {
		t.Fatal(err)
	}

	if _, err = store.Save(directory, Directory, initial.Revision, "TARGET=private.example"); err != nil {
		t.Fatal(err)
	}

	if err = os.WriteFile(store.Path(directory, Directory), []byte("TARGET='broken"), 0600); err != nil {
		t.Fatal(err)
	}

	if _, err = store.Load(directory, Directory); err == nil {
		t.Fatal("malformed file became active")
	}

	broken := sha256.Sum256([]byte("TARGET='broken"))
	repaired, err := store.Save(directory, Directory, hex.EncodeToString(broken[:]), "TARGET=other.example")
	if err != nil || repaired.Snapshot.Redact("private.example") != "wraith::TARGET" {
		t.Fatalf("repair lost history: %v", err)
	}
}
