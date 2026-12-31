package fsutil

import (
	"errors"
	"io"
	"os"
	"path/filepath"
	"testing"
)

func TestFailedReplacementRetainsOriginalAndRemovesTemporaryFile(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "state")
	if err := Bytes(path, []byte("original")); err != nil {
		t.Fatal(err)
	}

	failure := errors.New("disk failure")
	err := Atomic(path, func(w io.Writer) error { _, _ = w.Write([]byte("incomplete")); return failure })
	if !errors.Is(err, failure) {
		t.Fatal("write failure was swallowed")
	}

	data, err := os.ReadFile(path)
	if err != nil || string(data) != "original" {
		t.Fatal("original replaced after failed write")
	}

	entries, err := os.ReadDir(dir)
	if err != nil || len(entries) != 1 {
		t.Fatal("temporary file leaked")
	}

	info, err := os.Stat(path)
	if err != nil || info.Mode().Perm() != 0600 {
		t.Fatal("private mode lost")
	}

	if _, err := ReadLimit(path, 3); err == nil {
		t.Fatal("oversized state accepted")
	}
}

// TestALinkStaysWhenItsFileIsReplaced also one to a file that is not there yet, but not one into a missing folder.
func TestALinkStaysWhenItsFileIsReplaced(t *testing.T) {
	for name, test := range map[string]struct {
		link    string
		written string
	}{
		"relative":       {"../dots/file", "dots/file"},
		"over a link":    {"../dots/second", "dots/file"},
		"no file yet":    {"../dots/new", "dots/new"},
		"missing folder": {"../gone/file", ""},
		"to itself":      {"file", ""},
	} {
		t.Run(name, func(t *testing.T) {
			root := t.TempDir()
			for _, folder := range []string{"config", "dots"} {
				if err := os.Mkdir(filepath.Join(root, folder), 0o700); err != nil {
					t.Fatal(err)
				}
			}
			if err := os.WriteFile(filepath.Join(root, "dots/file"), []byte("old"), 0o600); err != nil {
				t.Fatal(err)
			}
			path := filepath.Join(root, "config/file")
			for link, target := range map[string]string{filepath.Join(root, "dots/second"): "file", path: test.link} {
				if err := os.Symlink(target, link); err != nil {
					t.Fatal(err)
				}
			}

			err := Linked(path, []byte("new"))
			if to, _ := os.Readlink(path); to != test.link {
				t.Fatalf("the link leads to %q", to)
			}
			if test.written == "" {
				if _, gone := os.Stat(filepath.Join(root, "gone")); err == nil || gone == nil {
					t.Fatalf("written: %v", err)
				}
				return
			}
			if data, readErr := os.ReadFile(filepath.Join(root, test.written)); err != nil || string(data) != "new" {
				t.Fatalf("%q, %v, %v", data, err, readErr)
			}
		})
	}
}
