package config

import (
	"os"
	"strings"
	"testing"
)

const written = `# my wraith
version: 7

# the model i like
model: "qwen"   # quoted
editor: [nvim, '-u', NONE]  # no plugins


appearance:
  # it blinks
  activity_shine: false

  preview_lines: 3 # enough
  # end of appearance

# shells
shell:
  - zsh
  - -i # interactive
packages: {} # none yet
providers:
  local: &local
    kind: openai
    base_url: http://127.0.0.1:1/v1
    headers: {x-a: one, x-b: two}
    system_prompt: |
      be brief
      # no comment

      ever
  other: *local
themes: {}
# theme: nord
`

// TestAChangedSettingLeavesTheRestOfTheFile as it was written, line by line, whatever its line endings are.
func TestAChangedSettingLeavesTheRestOfTheFile(t *testing.T) {
	for name, test := range map[string]struct {
		change   func(*Config)
		old, new string
	}{
		"nothing":            {func(c *Config) {}, "", ""},
		"a quoted text":      {func(c *Config) { c.Model = "gpt" }, `model: "qwen"   # quoted`, `model: "gpt" # quoted`},
		"inside a group":     {func(c *Config) { c.Appearance.PreviewLines = 5 }, "  preview_lines: 3 # enough", "  preview_lines: 5 # enough"},
		"new in a group":     {func(c *Config) { c.Appearance.Mouse = false }, "  preview_lines: 3 # enough\n", "  preview_lines: 3 # enough\n  mouse: false\n"},
		"a new setting":      {func(c *Config) { c.Theme = "dusk" }, "themes: {}\n", "themes: {}\ntheme: dusk\n"},
		"a new group":        {func(c *Config) { c.Packages["rift"] = map[string]any{"share": true} }, "packages: {} # none yet\n", "packages: # none yet\n  rift:\n    share: true\n"},
		"a list in one line": {func(c *Config) { c.Editor = []string{"vim"} }, "[nvim, '-u', NONE]  # no plugins", "[vim] # no plugins"},
		"an entry of a list": {func(c *Config) { c.Shell = []string{"bash", "-i"} }, "  - zsh\n", "  - bash\n"},
		"a map in one line": {func(c *Config) {
			for _, name := range []string{"local", "other"} {
				p := c.Providers[name]
				p.Headers = map[string]string{"x-a": "three"}
				c.Providers[name] = p
			}
		}, "{x-a: one, x-b: two}", "{x-a: three}"},
		"what another repeats": {func(c *Config) {
			p := c.Providers["local"]
			p.BaseURL = "http://127.0.0.1:2/v1"
			c.Providers["local"] = p
		}, "", ""},
	} {
		for _, ending := range []string{"\n", "\r\n"} {
			path := File(t.TempDir())
			text := strings.ReplaceAll(written, "\n", ending)
			if err := os.WriteFile(path, []byte(text), 0o600); err != nil {
				t.Fatal(err)
			}
			c, err := Load(path)
			if err != nil {
				t.Fatal(err)
			}
			test.change(&c)
			if err := Save(path, c); err != nil {
				t.Fatalf("%s: %v", name, err)
			}

			saved, _ := os.ReadFile(path)
			if name == "what another repeats" {
				got, err := Load(path)
				if err != nil || got.Providers["local"].BaseURL != "http://127.0.0.1:2/v1" || got.Providers["other"].BaseURL != "http://127.0.0.1:1/v1" || !strings.Contains(string(saved), "# theme: nord") {
					t.Errorf("%s: %v\n%s", name, err, saved)
				}
				continue
			}
			want := strings.Replace(text, strings.ReplaceAll(test.old, "\n", ending), strings.ReplaceAll(test.new, "\n", ending), 1)
			if string(saved) != want {
				t.Errorf("%s became\n%s", name, saved)
			}
		}
	}
}

// TestAnOlderFileIsBroughtUpWithItsComments while the settings of packages move.
func TestAnOlderFileIsBroughtUpWithItsComments(t *testing.T) {
	path := File(t.TempDir())
	old := `# mine
version: 4 # old
theme: phosphor

execution:
    # ask me nothing
    mode: auto
    max_jobs: 2 # few
keymaps:
    # the shell
    - {mode: chat.normal, keys: gt, action: terminal.side} # mine
    # the help
    - {mode: chat.normal, keys: gh, action: command.help}
`
	if err := os.WriteFile(path, []byte(old), 0o600); err != nil {
		t.Fatal(err)
	}
	c, err := Load(path)
	if err != nil {
		t.Fatal(err)
	}
	if err := Save(path, c); err != nil {
		t.Fatal(err)
	}
	saved, _ := os.ReadFile(path)
	for _, line := range []string{"# mine\n", "# old\n", "\n\nexecution:\n    # ask me nothing\n    max_jobs: 2 # few\n", "    # the help\n    - {mode: chat.normal, keys: gh, action: command.help}\n", "packages:\n    approval:\n        mode: auto\n", "    # the shell\n    - {mode: chat.normal, keys: gt, action: command.terminal} # mine\n"} {
		if !strings.Contains(string(saved), line) {
			t.Errorf("%q is not in\n%s", line, saved)
		}
	}
	if kept, err := os.ReadFile(path + ".v4"); err != nil || string(kept) != old {
		t.Errorf("kept %q: %v", kept, err)
	}
}

// TestAnUnusualFileTakesEveryChange one after another.
func TestAnUnusualFileTakesEveryChange(t *testing.T) {
	for text, want := range map[string]string{
		"version: 5\nexecution: # how\n  mode: auto\n# my look\nappearance:\n  mouse: true\n":      "version: 7\nexecution: {} # how\n# my look\nappearance:\n  mouse: false\npackages:\n  approval:\n    mode: auto\ntheme: dusk\n",
		"version: 5\nproviders: # old\n  codex:\n    kind: codex-cli\n# more\ntips: true\n":        "version: 7\nproviders: {} # old\n# more\ntips: true\ntheme: dusk\nappearance:\n    mouse: false\n",
		"host: \"http://127.0.0.1:1/\u2028\"\n# a\rappearance: {mouse: true} # b\n# c\ntheme: x\n": "host: \"http://127.0.0.1:1/\u2028\"\n# a\rappearance: {mouse: false} # b\n# c\ntheme: dusk\n",
		"# notes\n{}\n":                   "# notes\n\ntheme: dusk\nappearance:\n    mouse: false\n",
		"? theme\n: x\ntips: true\n...\n": "theme: dusk\ntips: true\nappearance:\n    mouse: false\n...\n",
	} {
		path := File(t.TempDir())
		if err := os.WriteFile(path, []byte(text), 0o600); err != nil {
			t.Fatal(err)
		}
		for _, change := range []func(*Config){func(c *Config) { c.Theme = "dusk" }, func(c *Config) { c.Appearance.Mouse = false }} {
			c, err := Load(path)
			if err != nil {
				t.Fatal(err)
			}
			change(&c)
			if err := Save(path, c); err != nil {
				t.Errorf("%q: %v", text, err)
			}
		}
		if saved, _ := os.ReadFile(path); string(saved) != want {
			t.Errorf("%q became %q", text, saved)
		}
	}
}

// TestAFileThatCannotTakeAChangeStaysAsItIs instead of being written anew.
func TestAFileThatCannotTakeAChangeStaysAsItIs(t *testing.T) {
	path := File(t.TempDir())
	text := "providers:\n  one: &one\n    kind: openai\n    base_url: http://127.0.0.1:1/v1\n    headers: &sent {x-a: b, x-c: d}\n  two:\n    <<: *one\n    headers:\n      <<: *sent\n      x-e: f\n"
	if err := os.WriteFile(path, []byte(text), 0o600); err != nil {
		t.Fatal(err)
	}
	c, err := Load(path)
	if err != nil {
		t.Fatal(err)
	}
	p := c.Providers["two"]
	p.Headers = map[string]string{"x-e": "f"}
	c.Providers["two"] = p
	if err := Save(path, c); err == nil || !strings.Contains(err.Error(), "by hand") {
		t.Fatalf("saved: %v", err)
	}
	if kept, _ := os.ReadFile(path); string(kept) != text {
		t.Fatalf("became\n%s", kept)
	}
}
