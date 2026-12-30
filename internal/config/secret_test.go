package config

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// TestSecretFollowsLinksAndPatterns names the places by their own path, through links and as a shell may find them.
func TestSecretFollowsLinksAndPatterns(t *testing.T) {
	home := t.TempDir()
	directory, data, dots := filepath.Join(home, ".config", "wraith"), filepath.Join(home, ".local", "share", "wraith"), filepath.Join(home, "dots")
	for _, path := range []string{directory, data, dots, filepath.Join(home, "work")} {
		if err := os.MkdirAll(path, 0o700); err != nil {
			t.Fatal(err)
		}
	}
	for _, path := range []string{filepath.Join(dots, "wraith.yaml"), filepath.Join(directory, "config.yaml.v4"), filepath.Join(directory, "init.lua"), filepath.Join(dots, "values.env"), filepath.Join(dots, "work.json")} {
		if err := os.WriteFile(path, []byte("x"), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	for _, path := range []string{filepath.Join(directory, "variables"), filepath.Join(dots, "signs")} {
		if err := os.Mkdir(path, 0o700); err != nil {
			t.Fatal(err)
		}
	}
	for from, to := range map[string]string{filepath.Join(data, "chatgpt"): filepath.Join(dots, "signs"), filepath.Join(directory, "variables", "global.env"): filepath.Join(dots, "values.env"), filepath.Join(dots, "signs", "work.json"): filepath.Join(dots, "work.json"),
		filepath.Join(directory, "config.yaml"): filepath.Join(dots, "wraith.yaml"), filepath.Join(home, "work", "conf"): directory} {
		if err := os.Symlink(to, from); err != nil {
			t.Fatal(err)
		}
	}
	for _, c := range []struct {
		path    string
		pattern bool
		want    string
	}{
		{".config/wraith/config.yaml", false, "in"}, {".config/wraith/config.yaml.v4", false, "in"}, {".config/wraith/variables/new.env", false, "in"},
		{".local/share/wraith/chatgpt/default.json", false, "in"}, {"dots/wraith.yaml", false, "in"}, {"work/conf/config.yaml", false, "in"},
		{"work/../.config/wraith/config.yaml", false, "in"}, {".config/wraith/init.lua", false, ""}, {".config/wraith", false, "above"}, {"", false, "above"},
		{"dots/signs/default.json", false, "in"}, {".config/wraith/variables/global.env", false, "in"}, {"dots/values.env", false, "in"}, {"dots/work.json", false, "in"},
		{".config/wraith/[!x]onfig.yaml", true, "in"}, {strings.Repeat("a/", 3000), false, ""}, {"work", false, ""}, {".local/share/wraith/sessions/x.json", false, ""}, {".config/wraith/*", false, ""},
		{".config/wraith/*", true, "in"}, {".config/*/config.yam?", true, "in"}, {"work/conf/[bc]onfig.yaml", true, "in"}, {".*", true, "above"},
		{"w*", true, ""}, {"*", true, "above"}, {"$X/wraith/config.yaml", true, "in"}, {"**", true, "in"}, {".config/wraith/*.lua", true, ""}, {"d*/*.yaml", true, "in"},
	} {
		if got := Secret(home+"/"+c.path, directory, data, c.pattern); got != c.want {
			t.Errorf("%q as a pattern %t is %q, not %q", c.path, c.pattern, got, c.want)
		}
	}

	// ** goes through no hidden folder of itself.
	plain := t.TempDir()
	for path, want := range map[string]string{"**": "", "**/*.yaml": "", ".config/**": "in", "**/.config/wraith/*": "in"} {
		if got := Secret(plain+"/"+path, filepath.Join(plain, ".config", "wraith"), filepath.Join(plain, ".local", "share", "wraith"), true); got != want {
			t.Errorf("%q is %q, not %q", path, got, want)
		}
	}
}
