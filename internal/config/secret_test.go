package config

import (
	"os"
	"path/filepath"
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
	for _, path := range []string{filepath.Join(dots, "wraith.yaml"), filepath.Join(directory, "config.yaml.v4"), filepath.Join(directory, "init.lua")} {
		if err := os.WriteFile(path, []byte("x"), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	for from, to := range map[string]string{filepath.Join(directory, "config.yaml"): filepath.Join(dots, "wraith.yaml"), filepath.Join(home, "work", "conf"): directory} {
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
		{"work", false, ""}, {".local/share/wraith/sessions/x.json", false, ""}, {".config/wraith/*", false, ""},
		{".config/wraith/*", true, "in"}, {".config/*/config.yam?", true, "in"}, {"work/conf/[bc]onfig.yaml", true, "in"}, {".*", true, "above"},
		{"w*", true, ""}, {"*", true, "above"}, {"$X/wraith/config.yaml", true, "in"}, {"**", true, "in"}, {".config/wraith/*.lua", true, ""}, {"d*/*.yaml", true, "in"},
	} {
		if got := Secret(home+"/"+c.path, directory, data, c.pattern); got != c.want {
			t.Errorf("%q as a pattern %t is %q, not %q", c.path, c.pattern, got, c.want)
		}
	}
}
