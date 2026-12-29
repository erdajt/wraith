package ui

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"
	"unsafe"

	"github.com/erdajt/wraith/internal/session"
	"golang.org/x/sys/unix"
)

func TestFileMutation(t *testing.T) {
	for _, tc := range []struct{ operation, name string }{
		{"replace", "replace"}, {"remove", "remove"}, {"replace", "nested create"},
		{"replace", "restored mode"}, {"replace", "invalid mode"},
		{"replace", "replaced leaf"}, {"remove", "replaced leaf"},
		{"replace", "changed mode"}, {"remove", "changed mode"},
		{"replace", "changed contents"}, {"remove", "changed contents"},
		{"replace", "concurrent create"}, {"remove", "concurrent create"},
		{"replace", "moved parent"}, {"remove", "moved parent"},
		{"replace", "linked parent"}, {"remove", "linked parent"},
		{"replace", "linked leaf"}, {"remove", "linked leaf"},
		{"replace", "fifo"}, {"remove", "fifo"},
		{"remove", "absent baseline"}, {"remove", "missing leaf"},
	} {
		t.Run(tc.operation+"/"+tc.name, func(t *testing.T) {
			name := tc.name
			directory := filepath.Join(t.TempDir(), "original")
			if err := os.Mkdir(directory, 0o700); err != nil {
				t.Fatal(err)
			}
			path := filepath.Join(directory, "file")
			if name == "nested create" {
				path = filepath.Join(directory, "new", "nested", "file")
			} else if name != "concurrent create" && name != "absent baseline" {
				if err := os.WriteFile(path, []byte("before"), 0o640); err != nil {
					t.Fatal(err)
				}
			}
			before, err := session.ObserveFile(path)
			if err != nil {
				t.Fatal(err)
			}

			if name == "replace" || name == "nested create" || name == "restored mode" {
				var result fileMutation
				if name == "restored mode" {
					parent, err := fileDirectory(directory, false)
					if err != nil {
						t.Fatal(err)
					}
					defer parent.Close()
					result = (fileTarget{path: path, directory: parent}).replace(before, []byte("after"), 0o600)
				} else {
					result = writeChange(&fileChange{Path: path, target: path, before: before, Content: "after"})
				}
				data, readErr := os.ReadFile(path)
				mode := uint32(0o640)
				if name == "nested create" {
					mode = 0o644
				} else if name == "restored mode" {
					mode = 0o600
				}
				if result.err != nil || !result.written || readErr != nil || string(data) != "after" || result.after.Mode != mode || result.after.Size != 5 || result.after.Inode == 0 {
					t.Fatalf("replacement: %+v, %q, %v", result, data, readErr)
				}
				var actual unix.Stat_t
				if err := unix.Lstat(path, &actual); err != nil || actual.Mode&unix.S_IFMT != unix.S_IFREG || actual.Mode&0o777 != mode || actual.Ino == before.State.Inode {
					t.Fatalf("actual replacement identity/mode: %+v, %v", actual, err)
				}
				entries, err := os.ReadDir(filepath.Dir(path))
				if err != nil || len(entries) != 1 {
					t.Fatalf("successful replacement left staging files: %v", err)
				}
				return
			}

			parent, err := fileDirectory(directory, false)
			if err != nil {
				t.Fatal(err)
			}
			defer parent.Close()
			retained := directory
			switch name {
			case "replaced leaf", "linked leaf", "fifo":
				err = os.Rename(path, path+"-original")
				if err == nil {
					switch name {
					case "replaced leaf":
						err = os.WriteFile(path, []byte("before"), 0o640)
					case "linked leaf":
						err = os.Symlink(path+"-original", path)
					case "fifo":
						err = unix.Mkfifo(path, 0o640)
					}
				}
			case "changed mode":
				err = os.Chmod(path, 0o600)
			case "changed contents":
				err = os.WriteFile(path, []byte("edited"), 0o640)
			case "missing leaf":
				err = os.Remove(path)
			case "concurrent create":
				err = os.WriteFile(path, []byte("before"), 0o640)
			case "moved parent", "linked parent":
				retained = directory + "-original"
				err = os.Rename(directory, retained)
				if err == nil {
					if name == "linked parent" {
						err = os.Symlink(retained, directory)
					} else {
						err = os.Mkdir(directory, 0o700)
						if err == nil {
							err = os.WriteFile(path, []byte("substitute"), 0o640)
						}
					}
				}
			}
			if err != nil {
				t.Fatal(err)
			}
			if name == "changed contents" {
				var actual unix.Stat_t
				if err := unix.Lstat(path, &actual); err != nil || actual.Ino != before.State.Inode {
					t.Fatalf("content conflict did not preserve inode: %+v, %v", actual, err)
				}
			}

			target := fileTarget{path: path, directory: parent}
			var result fileMutation
			if tc.operation == "remove" {
				result = target.remove(before)
			} else {
				mode := os.FileMode(0o640)
				if name == "invalid mode" {
					mode |= os.ModeSetuid
				}
				result = target.replace(before, []byte("after"), mode)
			}
			if name == "remove" {
				_, err := os.Lstat(path)
				entries, listErr := os.ReadDir(directory)
				if !result.written || result.err != nil || result.after != (session.FileState{}) || !errors.Is(err, os.ErrNotExist) || listErr != nil || len(entries) != 0 {
					t.Fatalf("removal: %+v, stat %v, entries %v, list %v", result, err, entries, listErr)
				}
				return
			}
			if result.err == nil || result.written || result.after.Exists {
				t.Fatalf("conflicting target replaced: %+v", result)
			}
			if name == "invalid mode" {
				after, err := session.ObserveFile(path)
				if err != nil || after.State != before.State || string(after.Data) != string(before.Data) {
					t.Fatalf("invalid mode changed original: %+v, %v", after.State, err)
				}
			}
			if name == "missing leaf" || name == "absent baseline" {
				if _, err := os.Lstat(path); !errors.Is(err, os.ErrNotExist) {
					t.Fatalf("missing target changed: %v", err)
				}
			} else if name != "fifo" {
				want := "before"
				if name == "moved parent" {
					want = "substitute"
				} else if name == "changed contents" {
					want = "edited"
				}
				if data, err := os.ReadFile(path); err != nil || string(data) != want {
					t.Fatalf("conflict modified: %q, %v", data, err)
				}
			}
			if name == "fifo" || name == "linked leaf" {
				kind := os.ModeNamedPipe
				if name == "linked leaf" {
					kind = os.ModeSymlink
				}
				info, err := os.Lstat(path)
				if err != nil || info.Mode().Type() != kind {
					t.Fatalf("refused leaf changed type: %v", err)
				}
			}
			directories := []string{retained}
			if name == "moved parent" {
				directories = append(directories, directory)
			}
			for _, directory := range directories {
				entries, err := os.ReadDir(directory)
				if err != nil {
					t.Fatal(err)
				}
				for _, entry := range entries {
					if strings.HasPrefix(entry.Name(), ".pending-") {
						t.Fatal("staging file survived refusal")
					}
				}
			}
			if name == "moved parent" {
				if data, err := os.ReadFile(filepath.Join(retained, "file")); err != nil || string(data) != "before" {
					t.Fatalf("moved original modified: %q, %v", data, err)
				}
			}
		})
	}
}

func TestFileMutationSyncFailure(t *testing.T) {
	operation := os.Getenv("WRAITH_TEST_FILE_SYNC")
	if operation == "" {
		for _, name := range []string{"replace", "remove"} {
			t.Run(name, func(t *testing.T) {
				ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
				defer cancel()
				cmd := exec.CommandContext(ctx, os.Args[0], "-test.run=^TestFileMutationSyncFailure$")
				cmd.Env = append(os.Environ(), "WRAITH_TEST_FILE_SYNC="+name)
				if output, err := cmd.CombinedOutput(); err != nil {
					t.Fatalf("isolated directory sync failure: %v\n%s", err, output)
				}
			})
		}
		return
	}
	if operation != "replace" && operation != "remove" {
		t.Fatalf("unknown sync failure operation %q", operation)
	}

	runtime.LockOSThread()
	directory := t.TempDir()
	path := filepath.Join(directory, "file")
	if err := os.WriteFile(path, []byte("before"), 0o640); err != nil {
		t.Fatal(err)
	}
	before, err := session.ObserveFile(path)
	if err != nil {
		t.Fatal(err)
	}
	parent, err := fileDirectory(directory, false)
	if err != nil {
		t.Fatal(err)
	}
	arch := uint32(unix.AUDIT_ARCH_X86_64)
	if runtime.GOARCH == "arm64" {
		arch = unix.AUDIT_ARCH_AARCH64
	}
	filter := []unix.SockFilter{
		{Code: unix.BPF_LD | unix.BPF_W | unix.BPF_ABS, K: 4},
		{Code: unix.BPF_JMP | unix.BPF_JEQ | unix.BPF_K, K: arch, Jf: 5},
		{Code: unix.BPF_LD | unix.BPF_W | unix.BPF_ABS, K: 0},
		{Code: unix.BPF_JMP | unix.BPF_JEQ | unix.BPF_K, K: unix.SYS_FSYNC, Jf: 3},
		{Code: unix.BPF_LD | unix.BPF_W | unix.BPF_ABS, K: 16},
		{Code: unix.BPF_JMP | unix.BPF_JEQ | unix.BPF_K, K: uint32(parent.Fd()), Jf: 1},
		{Code: unix.BPF_RET | unix.BPF_K, K: unix.SECCOMP_RET_ERRNO | uint32(unix.EIO)},
		{Code: unix.BPF_RET | unix.BPF_K, K: unix.SECCOMP_RET_ALLOW},
	}
	program := unix.SockFprog{Len: uint16(len(filter)), Filter: &filter[0]}
	if err := unix.Prctl(unix.PR_SET_NO_NEW_PRIVS, 1, 0, 0, 0); err != nil {
		t.Fatal(err)
	}
	if err := unix.Prctl(unix.PR_SET_SECCOMP, unix.SECCOMP_MODE_FILTER, uintptr(unsafe.Pointer(&program)), 0, 0); err != nil {
		t.Fatal(err)
	}
	runtime.KeepAlive(filter)

	target := fileTarget{path: path, directory: parent}
	var result fileMutation
	if operation == "remove" {
		result = target.remove(before)
	} else {
		result = target.replace(before, []byte("after"), 0o640)
	}
	entries, listErr := os.ReadDir(directory)
	if !result.written || !errors.Is(result.err, unix.EIO) || listErr != nil {
		t.Fatalf("post-effect sync failure: %+v, list %v", result, listErr)
	}
	if operation == "remove" {
		if _, err := os.Lstat(path); !errors.Is(err, os.ErrNotExist) || result.after != (session.FileState{}) || len(entries) != 0 {
			t.Fatalf("post-unlink failure: %+v, stat %v, entries %v", result, err, entries)
		}
	} else {
		data, readErr := os.ReadFile(path)
		if readErr != nil || string(data) != "after" || result.after.Mode != 0o640 || result.after.Inode == before.State.Inode || len(entries) != 1 {
			t.Fatalf("post-rename failure: %+v, bytes %q, read %v, entries %v", result, data, readErr, entries)
		}
		var actual unix.Stat_t
		if err := unix.Lstat(path, &actual); err != nil || actual.Mode&unix.S_IFMT != unix.S_IFREG || actual.Mode&0o777 != 0o640 || actual.Ino == before.State.Inode {
			t.Fatalf("actual post-rename identity/mode: %+v, %v", actual, err)
		}
	}

	if err := os.RemoveAll(directory); err != nil {
		t.Fatal(err)
	}
	runtime.KeepAlive(parent)
	os.Exit(0)
}
