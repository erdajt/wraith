package distribution

import (
	"os"
	"path/filepath"
	"testing"
)

// TestTheFirstConfigurationIsWrittenOnce where there is none, whole or not at all.
func TestTheFirstConfigurationIsWrittenOnce(t *testing.T) {
	fresh := t.TempDir()
	if err := WriteConfiguration(fresh); err != nil {
		t.Fatal(err)
	}
	for _, name := range configurationFiles {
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
		count := 0
		if err := filepath.WalkDir(folder, func(_ string, entry os.DirEntry, err error) error {
			if err == nil && !entry.IsDir() {
				count++
			}
			return err
		}); err != nil || count != 1 {
			t.Fatalf("beside %s are %d files: %v", taken, count-1, err)
		}
	}

	blocked := t.TempDir()
	if err := os.WriteFile(filepath.Join(blocked, "lua"), nil, 0o600); err != nil {
		t.Fatal(err)
	}
	if err := WriteConfiguration(blocked); err == nil {
		t.Fatal("a folder that cannot be written is not said")
	}
	if _, err := os.Lstat(filepath.Join(blocked, "init.lua")); err == nil {
		t.Fatal("half a configuration was left behind")
	}
}
