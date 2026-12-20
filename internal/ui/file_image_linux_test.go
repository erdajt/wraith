package ui

import (
	"bytes"
	"crypto/sha256"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"syscall"
	"testing"

	"github.com/erdajt/wraith/internal/session"
	"golang.org/x/sys/unix"
)

func TestFileImage(t *testing.T) {
	for _, name := range []string{"absent", "missing parent", "empty", "binary", "limit", "oversize", "symlink", "fifo", "directory", "special mode", "not directory"} {
		t.Run(name, func(t *testing.T) {
			path := filepath.Join(t.TempDir(), "file")
			var data []byte
			switch name {
			case "binary":
				data = []byte{0, 0xff, '\r', '\n'}
			case "limit":
				data = bytes.Repeat([]byte{'x'}, changeLimit)
			case "oversize":
				data = bytes.Repeat([]byte{'x'}, changeLimit+1)
			}

			var err error
			switch name {
			case "absent", "missing parent":
				if name == "missing parent" {
					path = filepath.Join(path, "child")
				}
			case "symlink":
				err = os.Symlink("missing", path)
			case "fifo":
				err = unix.Mkfifo(path, 0o600)
			case "directory":
				err = os.Mkdir(path, 0o700)
			default:
				err = os.WriteFile(path, data, 0o640)
			}
			if err != nil {
				t.Fatal(err)
			}
			if name == "special mode" {
				if err := os.Chmod(path, 0o640|os.ModeSetuid); err != nil {
					t.Fatal(err)
				}
				info, err := os.Lstat(path)
				if err != nil || info.Mode()&os.ModeSetuid == 0 {
					t.Fatalf("fixture did not retain the special mode: %v", err)
				}
			}
			if name == "not directory" {
				path = filepath.Join(path, "child")
			}

			image, err := fileImage(path)
			switch name {
			case "absent", "missing parent":
				if err != nil || image.State != (session.FileState{}) || image.Data != nil {
					t.Fatalf("absent image: %+v, %v", image, err)
				}
				if _, err := fileText(path); !errors.Is(err, os.ErrNotExist) {
					t.Fatalf("missing-file compatibility: %v", err)
				}
				if name == "missing parent" {
					if _, err := os.Lstat(filepath.Dir(path)); !errors.Is(err, os.ErrNotExist) {
						t.Fatalf("observation created a parent: %v", err)
					}
				}
			case "empty", "binary", "limit":
				if err != nil {
					t.Fatal(err)
				}
				info, err := os.Stat(path)
				if err != nil {
					t.Fatal(err)
				}
				stat := info.Sys().(*syscall.Stat_t)
				want := session.FileState{Exists: true, Mode: uint32(info.Mode().Perm()), Size: info.Size(),
					Hash: fmt.Sprintf("%x", sha256.Sum256(data)), Device: uint64(stat.Dev), Inode: stat.Ino,
					Modified: info.ModTime().UnixNano(), Changed: stat.Ctim.Sec*1e9 + stat.Ctim.Nsec}
				if !bytes.Equal(image.Data, data) || image.State != want {
					t.Fatalf("observed %d bytes, %+v; want %d bytes, %+v", len(image.Data), image.State, len(data), want)
				}
			default:
				if err == nil || image.State != (session.FileState{}) || image.Data != nil {
					t.Fatalf("unreadable target produced an image: %+v, %v", image.State, err)
				}
				if name == "not directory" && !errors.Is(err, unix.ENOTDIR) {
					t.Fatalf("non-directory parent: %v", err)
				}
			}
		})
	}
}
