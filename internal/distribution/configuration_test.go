package distribution

import (
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
)

// firstFiles are what a first start writes.
var firstFiles = []string{"init.lua", "lua/plugins/colorschemes.lua", "lua/plugins/init.lua"}

// filesIn lists every file below a folder.
func filesIn(t *testing.T, folder string) (files []string) {
	t.Helper()
	if err := filepath.WalkDir(folder, func(path string, entry os.DirEntry, err error) error {
		if err == nil && !entry.IsDir() || strings.Contains(path, ".wraith-first.") {
			files = append(files, strings.TrimPrefix(path, folder+"/"))
		}
		return err
	}); err != nil {
		t.Fatal(err)
	}
	return files
}

// TestFirstStartsAtOnceEndTheSameWay and leave nothing of their own behind.
func TestFirstStartsAtOnceEndTheSameWay(t *testing.T) {
	for range 200 {
		folder := t.TempDir()
		var starts sync.WaitGroup
		errs := make([]error, 3)
		for index := range errs {
			starts.Go(func() { errs[index] = WriteConfiguration(folder) })
		}
		starts.Wait()
		if files := filesIn(t, folder); !slices.Equal(files, firstFiles) || slices.ContainsFunc(errs, func(err error) bool { return err != nil }) {
			t.Fatalf("%v %v", files, errs)
		}
	}
}

// TestAKilledFirstStartIsFinished by the next one, while a folder with anything else in it stays as it is.
func TestAKilledFirstStartIsFinished(t *testing.T) {
	folder := t.TempDir()
	if err := WriteConfiguration(folder); err != nil {
		t.Fatal(err)
	}
	for _, change := range []func() error{
		func() error { return nil },
		func() error { return os.WriteFile(filepath.Join(folder, "lua/plugins/mine.lua"), nil, 0o600) },
		func() error { return os.Remove(filepath.Join(folder, "lua/plugins/mine.lua")) },
		func() error {
			return os.WriteFile(filepath.Join(folder, "lua/plugins/init.lua"), []byte("return {}"), 0o600)
		},
	} {
		if err := errors.Join(change(), os.Remove(filepath.Join(folder, "init.lua"))); err != nil && !errors.Is(err, os.ErrNotExist) {
			t.Fatal(err)
		}
		before := filesIn(t, folder)
		if err := WriteConfiguration(folder); err != nil {
			t.Fatal(err)
		}
		finished := writtenHere(filepath.Join(folder, "lua", "plugins"))
		if want := before; finished {
			if got := filesIn(t, folder); !slices.Equal(got, firstFiles) {
				t.Fatalf("it is not finished: %v", got)
			}
		} else if got := filesIn(t, folder); !slices.Equal(got, want) {
			t.Fatalf("beside other files it wrote %v", got)
		}
	}
}

// TestTheFirstConfigurationIsWrittenOnce where there is none, whole or not at all.
func TestTheFirstConfigurationIsWrittenOnce(t *testing.T) {
	fresh := t.TempDir()
	if err := WriteConfiguration(fresh); err != nil {
		t.Fatal(err)
	}
	for _, name := range firstFiles {
		want, _ := configuration.ReadFile("assets/config/" + name)
		if got, err := os.ReadFile(filepath.Join(fresh, name)); err != nil || len(want) == 0 || string(got) != string(want) {
			t.Fatalf("%s: %v\n%s", name, err, got)
		}
	}

	for _, taken := range []string{"init.lua", "lua/plugins/mine.lua", "lua/plugins.lua"} {
		folder := t.TempDir()
		path := filepath.Join(folder, taken)
		if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, nil, 0o600); err != nil {
			t.Fatal(err)
		}
		if err := WriteConfiguration(folder); err != nil {
			t.Fatal(err)
		}
		if files := filesIn(t, folder); !slices.Equal(files, []string{taken}) {
			t.Fatalf("beside %s: %v", taken, files)
		}
	}

	blocked := t.TempDir()
	if err := os.WriteFile(filepath.Join(blocked, "lua"), nil, 0o600); err != nil {
		t.Fatal(err)
	}
	if err := WriteConfiguration(blocked); err == nil {
		t.Fatal("a folder that cannot be written is not said")
	}
	if files := filesIn(t, blocked); !slices.Equal(files, []string{"lua"}) {
		t.Fatalf("half a configuration was left behind: %v", files)
	}
}
