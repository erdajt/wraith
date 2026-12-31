package config

import (
	"errors"
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"reflect"
	"regexp"
	"slices"
	"strings"
	"testing"

	"gopkg.in/yaml.v3"
)

// TestDocumentedConfigIsTheDefault compares the documented file with the defaults, setting by setting. those of
// packages are the packages' own.
func TestDocumentedConfigIsTheDefault(t *testing.T) {
	const documented = "../../docs/config.example.yaml"
	if _, err := Load(documented); err != nil {
		t.Fatal(err)
	}
	file, err := os.ReadFile(documented)
	if err != nil {
		t.Fatal(err)
	}
	defaults, err := yaml.Marshal(Default())
	if err != nil {
		t.Fatal(err)
	}
	var has, wants map[string]any
	if err := errors.Join(yaml.Unmarshal(file, &has), yaml.Unmarshal(defaults, &wants)); err != nil {
		t.Fatal(err)
	}
	var compare func(path string, has, wants any)
	compare = func(path string, has, wants any) {
		fields, ok := wants.(map[string]any)
		given, same := has.(map[string]any)
		if !ok || !same {
			if fmt.Sprint(has) != fmt.Sprint(wants) {
				t.Errorf("%s is %v, the default %v", path, has, wants)
			}
			return
		}
		for name := range given {
			if _, known := fields[name]; !known {
				t.Errorf("%s/%s is not a default", path, name)
			}
		}
		for name, value := range fields {
			compare(path+"/"+name, given[name], value)
		}
	}
	delete(has, "packages")
	delete(wants, "packages")
	compare("", has, wants)
}

func TestHeaderModelDefaultAndChoices(t *testing.T) {
	for _, mode := range []string{"omitted", "auto", "show", "hide", "invalid"} {
		path := File(t.TempDir())
		source := "appearance:\n  header_model: " + mode + "\n"
		if mode == "omitted" {
			source, mode = "appearance:\n  mouse: false\n", "auto"
		}
		if err := os.WriteFile(path, []byte(source), 0600); err != nil {
			t.Fatal(err)
		}
		got, err := Load(path)
		if mode == "invalid" {
			if err == nil {
				t.Fatal("invalid header model accepted")
			}
		} else if err != nil || got.Appearance.HeaderModel != mode {
			t.Fatalf("mode %s: %+v %v", mode, got.Appearance, err)
		}
	}
}

func TestPromptCapDefaultsAndBounds(t *testing.T) {
	for _, count := range []int{-2, -1, 0, 1, 100, 101} {
		path := File(t.TempDir())
		source := fmt.Sprintf("appearance:\n  prompt_max_lines: %d\n", count)
		if count == -2 {
			source = "appearance:\n  mouse: false\n"
		}
		if err := os.WriteFile(path, []byte(source), 0600); err != nil {
			t.Fatal(err)
		}
		got, err := Load(path)
		if count == -1 || count == 101 {
			if err == nil {
				t.Fatal("accepted an invalid prompt cap")
			}
			continue
		}
		if count == -2 {
			count = 0
		}
		if err != nil || got.Appearance.PromptMaxLines != count {
			t.Fatalf("cap %d: %+v %v", count, got.Appearance, err)
		}
	}
}

func TestMouseScrollDefaultsBoundsAndPersistence(t *testing.T) {
	for _, count := range []int{-1, 0, 1, 20, 21} {
		path := File(t.TempDir())
		source := fmt.Sprintf("appearance:\n  mouse_scroll_lines: %d\n", count)
		if count == -1 {
			source, count = "version: 4\n", 3
		}
		if err := os.WriteFile(path, []byte(source), 0600); err != nil {
			t.Fatal(err)
		}
		got, err := Load(path)
		if count == 0 || count == 21 {
			if err == nil {
				t.Fatal("accepted invalid mouse scroll lines")
			}
			continue
		}
		if err != nil || got.Appearance.MouseScrollLines != count {
			t.Fatalf("load scroll lines %d: %v", count, err)
		}
		if err := Save(path, got); err != nil {
			t.Fatal(err)
		}
		got, err = Load(path)
		if err != nil || got.Appearance.MouseScrollLines != count {
			t.Fatalf("persist scroll lines %d: %v", count, err)
		}
	}
}

func TestPromptBorderDefaultsAndPersistence(t *testing.T) {
	for _, setting := range []string{"", "appearance:\n  prompt_border: false\n"} {
		path := File(t.TempDir())
		if err := os.WriteFile(path, []byte("version: 4\n"+setting), 0600); err != nil {
			t.Fatal(err)
		}
		c, err := Load(path)
		if err != nil || c.Appearance.PromptBorder != (setting == "") {
			t.Fatalf("load border: %+v %v", c.Appearance, err)
		}
		if err := Save(path, c); err != nil {
			t.Fatal(err)
		}
		got, err := Load(path)
		if err != nil || got.Appearance.PromptBorder != c.Appearance.PromptBorder {
			t.Fatalf("persist border: %+v %v", got.Appearance, err)
		}
	}
}

func TestPreviewLinesDefaultAndExplicitZero(t *testing.T) {
	for _, count := range []int{-2, -1, 0, 3, MaxPreviewLines, MaxPreviewLines + 1} {
		path := File(t.TempDir())
		source := fmt.Sprintf("appearance:\n  preview_lines: %d\n", count)
		if count == -2 {
			source = "appearance:\n  mouse: false\n"
		}
		if err := os.WriteFile(path, []byte(source), 0600); err != nil {
			t.Fatal(err)
		}
		got, err := Load(path)
		if count == -1 || count > MaxPreviewLines {
			if err == nil {
				t.Fatal("accepted out-of-range preview")
			}
			continue
		}
		if count == -2 {
			count = 3
		}
		if err != nil || got.Appearance.PreviewLines != count {
			t.Fatalf("default or explicit count lost: %d, %v", got.Appearance.PreviewLines, err)
		}
	}
}

func TestYAMLMigrationPreservesLegacyPreferences(t *testing.T) {
	dir := t.TempDir()
	c := Default()
	c.Editor = []string{"vim", "-n"}

	if err := Save(filepath.Join(dir, "config.json"), c); err != nil {
		t.Fatal(err)
	}

	got, err := LoadDirectory(dir)
	if err != nil || got.Editor[0] != "vim" {
		t.Fatalf("migration: %v", err)
	}

	got.Theme = "ice"

	if err := Save(File(dir), got); err != nil {
		t.Fatal(err)
	}

	got, err = LoadDirectory(dir)
	if err != nil || got.Theme != "ice" {
		t.Fatal("yaml did not take precedence")
	}

	if _, err := os.Stat(filepath.Join(dir, "config.json")); err != nil {
		t.Fatal("legacy config removed")
	}
}

func TestYAMLRoundTripPreservesMultilineArgumentsAndProviderText(t *testing.T) {
	for _, value := range []string{"\ncount=0\nexec /bin/sh -i\n", "\n\n", "first\r\nsecond\r\n", "  first\n    second\n\n", "first\nsecond"} {
		t.Run(value, func(t *testing.T) {
			c := Default()
			c.Shell = []string{"/bin/sh", "-c", value}
			c.Editor = []string{"nvim", "-c", value}
			profile := c.Providers["ollama"]
			profile.SystemPrompt = value
			profile.Extra = map[string]any{"notes": value}
			c.Providers["ollama"] = profile
			path := File(t.TempDir())
			if err := Save(path, c); err != nil {
				t.Fatal(err)
			}

			loaded, err := Load(path)
			if err != nil {
				t.Fatal(err)
			}
			for name, got := range map[string]string{
				"shell": loaded.Shell[2], "editor": loaded.Editor[2],
				"system": loaded.Providers["ollama"].SystemPrompt,
				"extra":  loaded.Providers["ollama"].Extra["notes"].(string),
			} {
				if got != value {
					t.Fatalf("%s changed: %q != %q", name, got, value)
				}
			}
		})
	}
}

func TestYAMLRejectsUnknownAndDuplicateFields(t *testing.T) {
	for _, source := range []string{"unknown: yes\n", "theme: ice\ntheme: ember\n", "theme: ice\n---\ntheme: ember\n"} {
		path := filepath.Join(t.TempDir(), "config.yaml")
		if err := os.WriteFile(path, []byte(source), 0600); err != nil {
			t.Fatal(err)
		}

		if _, err := Load(path); err == nil {
			t.Fatalf("accepted %q", source)
		}
	}
}

// TestLeaderKeysAreAddedToTheDefaultsOrReplaceThem as the file says, and are the same once it was saved. a file of an
// older version keeps exactly the keys it had.
func TestLeaderKeysAreAddedToTheDefaultsOrReplaceThem(t *testing.T) {
	all := "bindings: {m: model, s: settings, e: edit, h: help, c e: edit-response, c c: compact, c n: clear, c s: resume, c a: archives, i: instructions, p: pins, t: think"
	for text, want := range map[string]struct {
		added, gone string
		only        int
	}{
		"bindings:\n  x y: settings # mine\n":                        {added: "x y=settings m=model c c=compact"},
		"version: 7\nbindings:\n  m: provider\n":                     {added: "m=provider s=settings"},
		"bindings:\n  c: compact\n":                                  {added: "c=compact m=model", gone: "c c,c n,c s,c e,c a"},
		"bindings:\n  c c: compact # as ever\n  c: compact\n":        {added: "c=compact", gone: "c c,c n"},
		"bindings:\n  s a: settings.appearance\n":                    {added: "s a=settings.appearance", gone: "s"},
		"bindings:\n  t: false\n  p:\n  h: ''\n":                     {added: "m=model", gone: "t,p,h"},
		"default_bindings: false\nbindings:\n  b: blocks\n":          {added: "b=blocks", only: 1},
		"default_bindings: false\n":                                  {gone: "m,s"},
		"version: 6\nbindings:\n  b: blocks # mine\n  v: thinking\n": {added: "b=blocks", only: 1},
		"version: 6\nbindings:\n":                                    {gone: "m,s"},
		"version: 6\n" + all + "}\n":                                 {added: "m=model c a=archives", only: 12},
		"version: 6\n" + all + ", b: blocks}\n":                      {added: "b=blocks c a=archives", only: 13},
		"version: 6\ntheme: x\n":                                     {added: "m=model", only: 12},
	} {
		path := File(t.TempDir())
		if err := os.WriteFile(path, []byte(text), 0600); err != nil {
			t.Fatal(err)
		}
		c, err := Load(path)
		if err != nil {
			t.Errorf("%q: %v", text, err)
			continue
		}
		keys := c.LeaderBindings()
		for _, entry := range regexp.MustCompile(`(\S(?: \S)?)=(\S+)`).FindAllStringSubmatch(want.added, -1) {
			if keys[entry[1]] != entry[2] {
				t.Errorf("%q: %s is %q", text, entry[1], keys[entry[1]])
			}
		}
		for _, sequence := range strings.Split(want.gone, ",") {
			if _, there := keys[sequence]; there {
				t.Errorf("%q kept %s", text, sequence)
			}
		}
		if want.only > 0 && len(keys) != want.only {
			t.Errorf("%q has %v", text, keys)
		}

		c.Theme = "ice"
		if err := Save(path, c); err != nil {
			t.Fatal(err)
		}
		saved, _ := os.ReadFile(path)
		again, err := Load(path)
		if err != nil || !maps.Equal(again.LeaderBindings(), keys) || strings.Contains(text, "# mine") != strings.Contains(string(saved), "# mine") {
			t.Errorf("%q was saved as %q with %v: %v", text, saved, again.LeaderBindings(), err)
		}
	}

	path := File(t.TempDir())
	for _, text := range []string{"bindings:\n  b: blocks\n  b x: help\n", "bindings:\n  b: true\n"} {
		if err := os.WriteFile(path, []byte(text), 0600); err != nil {
			t.Fatal(err)
		}
		if _, err := Load(path); err == nil {
			t.Errorf("%q was accepted", text)
		}
	}
}

func TestSavedBindingsFollowRemovedCommandNames(t *testing.T) {
	path := File(t.TempDir())
	text := "default_bindings: false\nbindings:\n  m: models\n  c s: sessions\n  c h: chats\n  n: new\n  i: memory\n  p: providers\n  x: models qwen\n  k: model\n  v: thinking\n" +
		"keymaps:\n  - mode: chat.normal\n    keys: gv\n    action: command.thinking\n  - mode: chat.normal\n    keys: gm\n    action: command.models\n  - mode: chat.normal\n    keys: gn\n    action: command.newer\n"
	if err := os.WriteFile(path, []byte(text), 0600); err != nil {
		t.Fatal(err)
	}

	c, err := Load(path)
	if err != nil {
		t.Fatal(err)
	}
	want := map[string]string{"m": "model", "c s": "resume", "c h": "resume", "n": "clear", "i": "instructions", "p": "provider", "x": "model qwen", "k": "model"}
	if !maps.Equal(c.Bindings, want) {
		t.Fatalf("bindings: %v", c.Bindings)
	}
	if len(c.Keymaps) != 2 || c.Keymaps[0].Action != "command.model" || c.Keymaps[1].Action != "command.newer" {
		t.Fatalf("keymaps: %+v", c.Keymaps)
	}

	for sequence, command := range DefaultBindings() {
		if _, retired := retiredCommands[command]; retired || slices.Contains(removedCommands, command) {
			t.Fatalf("default binding %q names removed command %q", sequence, command)
		}
	}
}

// TestAConfigurationOfTheFirstVersionLeavesTheContextToTheModel drops the 8192 every old file carried and keeps a
// chosen size.
func TestAConfigurationOfTheFirstVersionLeavesTheContextToTheModel(t *testing.T) {
	for text, want := range map[string]int{"version: 1\ncontext: 8192\n": 0, "version: 1\ncontext: 16384\n": 16384, "version: 2\ncontext: 8192\n": 8192, "version: 3\ncontext: 8192\n": 8192} {
		path := File(t.TempDir())
		if err := os.WriteFile(path, []byte(text), 0600); err != nil {
			t.Fatal(err)
		}
		if c, err := Load(path); err != nil || c.Context != want || c.Version != 7 {
			t.Fatalf("%q loaded as context %d, version %d: %v", text, c.Context, c.Version, err)
		}
	}
}

// TestTheTwoOlderCallLimitsBecomeOne keeps the lower count the user chose, in either format, and takes the
// default where the file only holds what its version wrote for everyone.
func TestTheTwoOlderCallLimitsBecomeOne(t *testing.T) {
	for text, want := range map[string]int{
		"version: 2\nexecution:\n  max_steps: 8\n  max_reads: 16\n":         150,
		"version: 1\nexecution:\n  max_steps: 8\n":                          150,
		"version: 2\nexecution:\n  max_steps: 16\n  max_reads: 32\n":        16,
		"version: 2\nexecution:\n  max_steps: 8\n  max_reads: 32\n":         32,
		"version: 3\nexecution:\n  max_steps: 8\n  max_reads: 16\n":         8,
		"version: 4\nexecution:\n  max_steps: 150\n  max_reads: 150\n":      150,
		"version: 4\nexecution:\n  max_steps: 500\n  max_reads: 150\n":      500,
		"version: 4\nexecution:\n  max_steps: 40\n  tool_calls: 0\n":        0,
		`{"version": 4, "execution": {"max_steps": 300, "max_reads": 200}}`: 200,
		"version: 5\nexecution:\n  tool_calls: 0\n":                         0,
	} {
		path := File(t.TempDir())
		if strings.HasPrefix(text, "{") {
			path = filepath.Join(t.TempDir(), "config.json")
		}
		if err := os.WriteFile(path, []byte(text), 0600); err != nil {
			t.Fatal(err)
		}
		if c, err := Load(path); err != nil || c.Execution.ToolCalls != want || c.Version != 7 {
			t.Fatalf("%q loaded as %d tool calls, version %d: %v", text, c.Execution.ToolCalls, c.Version, err)
		}
	}
}

// TestASettingAnOlderBuildWroteIsDroppedOnLoad loads a file that still names predict, in either format, with no
// reply limit, or the action_protocol of a provider, and stays strict about a name no build ever wrote.
func TestASettingAnOlderBuildWroteIsDroppedOnLoad(t *testing.T) {
	for name, text := range map[string]string{"config.yaml": "version: 3\npredict: 4096\nthreads: 4\n", "config.json": `{"version": 3, "predict": 4096, "threads": 4}`} {
		path := filepath.Join(t.TempDir(), name)
		if err := os.WriteFile(path, []byte(text), 0600); err != nil {
			t.Fatal(err)
		}
		if c, err := Load(path); err != nil || c.ReplyLimit != 0 || c.Threads != 4 {
			t.Fatalf("%s loaded with a reply limit of %d and %d threads: %v", name, c.ReplyLimit, c.Threads, err)
		}
	}
	path := File(t.TempDir())
	if err := os.WriteFile(path, []byte("version: 4\nprovider: local\nproviders:\n  local:\n    kind: openai\n    action_protocol: text\n    base_url: http://localhost:1/v1\n    model: small\n"), 0600); err != nil {
		t.Fatal(err)
	}
	if c, err := Load(path); err != nil || c.Providers["local"].Model != "small" {
		t.Fatalf("a profile that names action_protocol loaded as %+v: %v", c.Providers["local"], err)
	}
	if err := os.WriteFile(path, []byte("version: 4\nappearance:\n  response_status: true\n  activity_shine: false\n"), 0600); err != nil {
		t.Fatal(err)
	}
	if c, err := Load(path); err != nil || c.Appearance.ActivityShine || !c.Appearance.PromptBorder {
		t.Fatalf("a file that names appearance.response_status loaded as %+v: %v", c.Appearance, err)
	}
	if err := os.WriteFile(path, []byte("version: 3\npredicts: 4096\n"), 0600); err != nil {
		t.Fatal(err)
	}
	if _, err := Load(path); err == nil {
		t.Fatal("a setting no build wrote was accepted")
	}
}

// TestAFileWithoutSettingsMeansTheDefaults and is left as it is.
func TestAFileWithoutSettingsMeansTheDefaults(t *testing.T) {
	for _, text := range []string{"", "\n", "# nothing yet\n# theme: nord\n", "---\n"} {
		dir := t.TempDir()
		if err := os.WriteFile(File(dir), []byte(text), 0o600); err != nil {
			t.Fatal(err)
		}
		c, err := LoadDirectory(dir)
		if err != nil || !reflect.DeepEqual(c, Default()) {
			t.Errorf("%q: %v", text, err)
		}
		if kept, err := os.ReadFile(File(dir)); err != nil || string(kept) != text {
			t.Errorf("%q became %q, %v", text, kept, err)
		}
	}
}
