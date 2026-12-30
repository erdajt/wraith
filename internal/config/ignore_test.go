package config

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

// TestSecretsStayOutOfARepository asks git what it would add of a configuration folder, and leaves a file of the user's
// own as it is.
func TestSecretsStayOutOfARepository(t *testing.T) {
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("git is not installed")
	}
	dir := t.TempDir()
	for _, name := range []string{"config.yaml", "config.yaml.v4", "config.json", "init.lua", "instructions.md", "wraith-lock.json", "variables/global.env"} {
		path := filepath.Join(dir, name)
		if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte("x\n"), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	if err := Ignore(dir); err != nil {
		t.Fatal(err)
	}
	git := func(arguments ...string) string {
		t.Helper()
		command := exec.Command("git", append([]string{"-C", dir}, arguments...)...)
		command.Env = append(os.Environ(), "GIT_CONFIG_GLOBAL=/dev/null", "GIT_CONFIG_SYSTEM=/dev/null")
		out, err := command.CombinedOutput()
		if err != nil {
			t.Fatalf("git %v: %v\n%s", arguments, err, out)
		}
		return string(out)
	}
	git("init", "-q")
	if added := strings.Fields(git("ls-files", "--others", "--exclude-standard")); strings.Join(added, " ") != ".gitignore init.lua instructions.md wraith-lock.json" {
		t.Fatalf("git would add %q", added)
	}

	path := filepath.Join(dir, ".gitignore")
	if err := os.WriteFile(path, []byte("mine\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := Ignore(dir); err == nil {
		t.Fatal("a file of the user's was not noticed")
	}
	if kept, err := os.ReadFile(path); err != nil || string(kept) != "mine\n" {
		t.Fatalf("the user's file became %q: %v", kept, err)
	}
}
