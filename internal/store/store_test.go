package store

import (
	"encoding/json"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/erdajt/wraith/internal/session"
)

func TestEncodedStorageLimit(t *testing.T) {
	s := Store{Root: t.TempDir()}
	v := session.New("local")
	v.Created, v.Updated = time.Unix(0, 0).UTC(), time.Unix(0, 0).UTC()
	v.Draft = "original"
	if err := s.Save(v); err != nil {
		t.Fatal(err)
	}
	original, err := s.Load(v.ID)
	if err != nil {
		t.Fatal(err)
	}

	v.Draft = "\x00\n\"\\<>&"
	encoded, err := json.Marshal(v)
	if err != nil {
		t.Fatal(err)
	}
	v.Draft += strings.Repeat("x", maxSession-len(encoded)-1)
	for _, extra := range []int{0, 1} {
		candidate := v
		candidate.Draft += strings.Repeat("x", extra)
		name, err := s.Archive(candidate)
		if extra == 1 {
			if err == nil || !strings.Contains(err.Error(), "exceeds storage limit") {
				t.Fatalf("oversized archive: %v", err)
			}
			if _, err := os.Stat(filepath.Join(s.Root, "archives", name)); !os.IsNotExist(err) {
				t.Fatalf("rejected archive was published: %v", err)
			}
			continue
		}

		if err != nil {
			t.Fatal(err)
		}
		loaded, err := s.ReadArchive(name)
		if err != nil || !reflect.DeepEqual(loaded, candidate) {
			t.Fatalf("exact-limit archive did not round trip: %v", err)
		}
	}

	v.Draft += strings.Repeat("x", 128)
	if err := s.Save(v); err == nil || !strings.Contains(err.Error(), "exceeds storage limit") {
		t.Fatalf("oversized save: %v", err)
	}
	loaded, err := s.Load(v.ID)
	if err != nil || !reflect.DeepEqual(loaded, original) {
		t.Fatalf("rejected save replaced original: %v", err)
	}

	for _, directory := range []string{"sessions", "archives"} {
		path := filepath.Join(s.Root, directory)
		info, err := os.Stat(path)
		if err != nil || info.Mode().Perm() != 0o700 {
			t.Fatalf("private directory %s: %v, %v", directory, info, err)
		}
		entries, err := os.ReadDir(path)
		if err != nil || len(entries) != 1 {
			t.Fatalf("unexpected files after failed save in %s: %v, %v", directory, entries, err)
		}
		info, err = entries[0].Info()
		if err != nil || !info.Mode().IsRegular() || info.Mode().Perm() != 0o600 {
			t.Fatalf("private stored file: %v, %v", info, err)
		}
	}
}

func TestArchiveSurvivesActiveReplacement(t *testing.T) {
	s := Store{Root: t.TempDir()}
	v := session.New("local")
	v.Messages = []session.Message{{Role: "user", Content: strings.Repeat("exact evidence 10.0.0.7:443\n", 100)}}
	v.FileHistory = v.ID
	checkpoint := session.FileCheckpoint{ID: session.ID(), Root: v.ID, Boundary: 7, Unavailable: "pending"}
	v.Messages[0].Checkpoint = &checkpoint

	if err := s.Save(v); err != nil {
		t.Fatal(err)
	}
	saved, err := s.Load(v.ID)
	if err != nil || saved.FileHistory != v.ID || len(saved.Messages) != 1 || saved.Messages[0].Checkpoint == nil || *saved.Messages[0].Checkpoint != checkpoint {
		t.Fatalf("saved session lost the prompt checkpoint: %v", err)
	}

	name, err := s.Archive(v)
	if err != nil {
		t.Fatal(err)
	}

	v.Messages = nil
	v.Summary = "shorter"

	if err = s.Save(v); err != nil {
		t.Fatal(err)
	}

	old, err := s.ReadArchive(name)
	if err != nil {
		t.Fatal(err)
	}

	if len(old.Messages) != 1 || !strings.Contains(old.Messages[0].Content, "10.0.0.7:443") {
		t.Fatal("archive lost evidence")
	}
	if old.FileHistory != v.ID || old.Messages[0].Checkpoint == nil || *old.Messages[0].Checkpoint != checkpoint {
		t.Fatal("archive lost the prompt checkpoint")
	}

	active, err := s.Load(v.ID)
	if err != nil {
		t.Fatal(err)
	}

	if active.Summary != "shorter" || len(active.Messages) != 0 {
		t.Fatal("active session not replaced")
	}

	b, err := os.ReadFile(filepath.Join(s.Root, "archives", name))
	if err != nil {
		t.Fatal(err)
	}

	if len(b) < 2 || b[0] != 0x1f || b[1] != 0x8b {
		t.Fatal("archive is not gzip")
	}
}

func TestSessionFileHistoryReferences(t *testing.T) {
	for _, name := range []string{"legacy", "root", "child", "foreign", "invalid"} {
		t.Run(name, func(t *testing.T) {
			s := Store{Root: t.TempDir()}
			value := session.New("local")
			switch name {
			case "root":
				value.FileHistory = value.ID
			case "child":
				value.Parent = session.ID()
				value.FileHistory = value.Parent
			case "foreign":
				value.FileHistory = session.ID()
			case "invalid":
				value.FileHistory = "../other"
			}
			invalid := name == "foreign" || name == "invalid"
			if err := s.Save(value); (err != nil) != invalid {
				t.Fatalf("save: %v", err)
			}
			if _, err := s.Archive(value); (err != nil) != invalid {
				t.Fatalf("archive: %v", err)
			}
			if invalid {
				if err := compressed(filepath.Join(s.Root, "sessions", value.ID+".json.gz"), value); err != nil {
					t.Fatal(err)
				}
			}
			loaded, err := s.Load(value.ID)
			if (err != nil) != invalid || !invalid && loaded.FileHistory != value.FileHistory {
				t.Fatalf("load: %+v, %v", loaded, err)
			}
		})
	}
}

func TestLockAndTraversal(t *testing.T) {
	s := Store{Root: t.TempDir()}
	unlock, err := s.Lock()
	if err != nil {
		t.Fatal(err)
	}

	if _, err = s.Lock(); err == nil {
		t.Fatal("concurrent writer accepted")
	}

	unlock()
	unlock, err = s.Lock()
	if err != nil {
		t.Fatal(err)
	}
	defer unlock()

	if _, err = s.Load("../../secret"); err == nil {
		t.Fatal("path traversal accepted")
	}

	if _, err = s.ReadArchive("../secret"); err == nil {
		t.Fatal("archive traversal accepted")
	}
}

func TestCorruptGzipFails(t *testing.T) {
	s := Store{Root: t.TempDir()}
	v := session.New("local")

	if err := s.Save(v); err != nil {
		t.Fatal(err)
	}

	p := filepath.Join(s.Root, "sessions", v.ID+".json.gz")
	b, _ := os.ReadFile(p)
	b[len(b)-1] ^= 0xff

	if err := os.WriteFile(p, b, 0o600); err != nil {
		t.Fatal(err)
	}

	if _, err := s.Load(v.ID); err == nil {
		t.Fatal("corrupt archive accepted")
	}
}
