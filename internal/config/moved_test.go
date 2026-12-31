package config

import (
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
)

// TestSettingsOfPackagesAreCarriedOver from their old names when the user chose them, also when the file is saved
// again. what no user chose stays out, and what stands under the new name holds.
func TestSettingsOfPackagesAreCarriedOver(t *testing.T) {
	type packages = map[string]map[string]any
	const untouched = "execution:\n  mode: manual\n  auto_share: mode\n  command_timeout: 10m\n  foreground_wait: 2m\n"
	for text, want := range map[string]struct {
		packages packages
	}{
		"version: 5\n" + untouched: {packages: packages{}},
		"version: 5\nexecution:\n  mode: auto\n  command_timeout: 1h\n  foreground_wait: 5s\n": {packages: packages{"approval": {"mode": "auto"}, "command": {"timeout": "1h", "wait": "5s"}}},
		"version: 5\nexecution:\n  command_timeout: 48h\n  foreground_wait: 100us\n":           {packages: packages{"command": {"timeout": "24h0m0s", "wait": "1ms"}}},
		"version: 5\nexecution:\n  command_timeout: +1.5h\n  foreground_wait: soon\n":          {packages: packages{"command": {"timeout": "1h30m0s", "wait": "soon"}}},
		"version: 2\nexecution:\n  mode: agent\n  max_steps: 8\n":                              {packages: packages{}},
		"version: 3\nexecution:\n  auto_share: false\n":                                        {packages: packages{}},
		"version: 3\nexecution:\n  auto_share: true\n":                                         {packages: packages{"approval": {"share": "on"}, "rift": {"share": true}}},
		"version: 4\nexecution:\n  auto_share: off\n":                                          {packages: packages{"approval": {"share": "off"}}},
		"version: 5\nexecution:\n  auto_share: on\npackages:\n  rift:\n    share: false\n":     {packages: packages{"approval": {"share": "on"}, "rift": {"share": false}}},
		"version: 4\nterminal:\n  overlay_width: 0.7\n  overlay_height: 0.6\n  split_width: 0.4\n  scrollback: 9\nkeys:\n  terminal_overlay: alt+e\n  terminal_split: alt+s\n  terminal_unfocus: ctrl+\\\n": {packages: packages{}},
		"version: 5\nterminal:\n  overlay_width: 0.5\n  split_width: 0.45\n  share: true\nkeys:\n  terminal_split: f6\n  send: ctrl+y\n":                                                                    {packages: packages{"rift": {"scratch_width": 0.5, "side_width": 0.45, "share": true, "side_key": "f6"}}},
		"version: 5\nkeymaps:\n  - mode: \"*\"\n    keys: <F5>\n    action: terminal.overlay\n  - mode: \"*\"\n    keys: gt\n    action: terminal.side\n":                                                   {packages: packages{"rift": {"scratch_key": "<F5>"}}},
		"version: 5\nexecution:\n  mode: auto\npackages:\n  approval:\n    mode: blocks\n":                                                                                                                  {packages: packages{"approval": {"mode": "blocks"}}},
		"version: 4\nkeys:\n  output_share: f4\n": {packages: packages{"rift": {"share_key": "f4"}, "tasks": {"share_key": "f4"}}},
		"version: 4\nkeys:\n  output_share: ctrl+g\n  output_follow: ctrl+t\n  output_editor: ctrl+o\n  job_cancel: ctrl+x\n": {packages: packages{}},
		"version: 4\nkeys:\n  output_follow: f5\n  output_editor: f6\n  job_cancel: f7\n":                                     {packages: packages{"tasks": {"follow_key": "f5", "editor_key": "f6", "stop_key": "f7"}}},
		"version: 6\nkeys:\n  output_follow: f5\n":                                                                            {packages: packages{}},
		"version: 5\nkeys:\n  output_follow: f5\n":                                                                            {packages: packages{}},
		"version: 4\nkeys:\n  agent_next: f8\n  agent_previous: alt+h\n":                                                      {packages: packages{"agents": {"next_key": "f8"}}},
		"version: 4\nappearance:\n  latest_user: false\n":                                                                     {packages: packages{"statusline": {"latest_prompt": false}}},
		"version: 4\nappearance:\n  latest_user: no\nterminal:\n  share: Yes\nkeys:\n  output_share: y\n":                     {packages: packages{"statusline": {"latest_prompt": false}, "rift": {"share": true, "share_key": "y"}, "tasks": {"share_key": "y"}}},
		"version: 4\nenvironment:\n  scope: directory\nkeys:\n  env_new: n\n  env_edit: e\n  env_remove: d\n  env_scope: g\n": {packages: packages{}},
		"version: 4\nenvironment:\n  scope: global\nkeys:\n  env_edit: ctrl+e\n":                                              {packages: packages{"veil": {"scope": "global", "edit_key": "ctrl+e"}}},
		"version: 5\nenvironment:\n":                                                                                          {packages: packages{}},
		"version: 3\nexecution:\n  auto_share: yes\n":                                                                         {packages: packages{"approval": {"share": "on"}, "rift": {"share": true}}},
		"version: 4\nappearance:\n  latest_user: true\n":                                                                      {packages: packages{}},
		"version: 5\nexecution:\n  mode: sometimes\n":                                                                         {packages: packages{"approval": {"mode": "sometimes"}}},
		"keys:\n  output_share: f4\n":                                                                                         {packages: packages{"rift": {"share_key": "f4"}, "tasks": {"share_key": "f4"}}},
	} {
		path := File(t.TempDir())
		if err := os.WriteFile(path, []byte(text), 0o600); err != nil {
			t.Fatal(err)
		}
		c, err := Load(path)
		if err != nil || !reflect.DeepEqual(c.Packages, want.packages) {
			t.Errorf("%q loaded as %v: %v", text, c.Packages, err)
			continue
		}
		if err := Save(path, c); err != nil {
			t.Fatal(err)
		}
		saved, _ := os.ReadFile(path)
		if again, err := Load(path); err != nil || !reflect.DeepEqual(again.Packages, want.packages) || strings.Contains(string(saved), "auto_share") {
			t.Errorf("%q was saved as %v: %v", text, again.Packages, err)
		}
	}

	for mode, keys := range map[string]string{"chat.normal": "gt", "*": "<Space>t", "prompt.normal": "<F5>", "prompt.insert": "<A-t>"} {
		written := File(t.TempDir())
		if err := os.WriteFile(written, []byte("version: 5\nkeymaps:\n  - {mode: '"+mode+"', keys: "+keys+", action: terminal.side}\n"), 0o600); err != nil {
			t.Fatal(err)
		}
		c, err := Load(written)
		if err != nil || len(c.Packages) != 0 || len(c.Keymaps) != 1 {
			t.Errorf("%s in %s loaded as %v and %v: %v", keys, mode, c.Packages, c.Keymaps, err)
		} else if kept := c.Keymaps[0]; kept.Mode != mode || kept.Keys != keys || kept.Action != "command.terminal" {
			t.Errorf("%s in %s became %+v", keys, mode, kept)
		}
	}

	path := filepath.Join(t.TempDir(), "config.json")
	if err := os.WriteFile(path, []byte(`{"version":4,"execution":{"mode":"blocks","auto_share":true}}`), 0o600); err != nil {
		t.Fatal(err)
	}
	if c, err := Load(path); err != nil || !reflect.DeepEqual(c.Packages, packages{"approval": {"mode": "blocks", "share": "on"}, "rift": {"share": true}}) {
		t.Errorf("json loaded as %v: %v", c.Packages, err)
	}
	if err := os.WriteFile(path, []byte(`{"execution":{"mode":"auto"},"packages":"none"}`), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := Load(path); err == nil {
		t.Error("packages that are none were accepted")
	}
}

// TestAScriptIsToldWhereASettingWent for each of the old names.
func TestAScriptIsToldWhereASettingWent(t *testing.T) {
	for path, want := range map[string]string{
		"execution.mode": "packages.approval.mode", "terminal.share": "packages.rift.share", "keys.terminal_split": "packages.rift.side_key",
	} {
		group, name, _ := strings.Cut(path, ".")
		err := Misplaced(map[string]any{group: map[string]any{name: "x"}})
		if err == nil || !strings.HasPrefix(err.Error(), path+" is now "+want+", ") {
			t.Errorf("%s: %v", path, err)
		}
	}
	if err := Misplaced(map[string]any{"appearance": map[string]any{"response_status": false}}); err == nil || err.Error() != Unknown("appearance.response_status").Error() || strings.Contains(err.Error(), "unknown") {
		t.Fatalf("a setting with nothing in its place: %v", err)
	}
	if err := Misplaced(map[string]any{"terminal": map[string]any{"scrollback": 9}, "keys": map[string]any{"send": "x"}}); err != nil {
		t.Error(err)
	}
}

// TestAFileOfAnEarlierVersionIsKept once and as it was, and an error in it names no line of another text.
func TestAFileOfAnEarlierVersionIsKept(t *testing.T) {
	path := filepath.Join(t.TempDir(), "config.yaml")
	for _, written := range []string{"# mine\nversion: 4\nexecution:\n  mode: auto\n", "version: 4\nmodel: other\n"} {
		if err := os.WriteFile(path, []byte(written), 0o600); err != nil {
			t.Fatal(err)
		}
		c, err := Load(path)
		if err != nil {
			t.Fatal(err)
		}
		for range 2 {
			if err := Save(path, c); err != nil {
				t.Fatal(err)
			}
		}
		if kept, err := os.ReadFile(path + ".v4"); err != nil || !strings.HasPrefix(string(kept), "# mine\nversion: 4\n") {
			t.Fatalf("kept %q, %v", kept, err)
		}
	}
	if found, _ := filepath.Glob(path + "*"); len(found) != 2 {
		t.Fatalf("there are %v", found)
	}

	for written, named := range map[string]bool{"version: 4\nexecution:\n  mode: auto\nsettled: x\n": false, "version: 5\n\nsettled: x\n": true} {
		if err := os.WriteFile(path, []byte(written), 0o600); err != nil {
			t.Fatal(err)
		}
		if _, err := Load(path); err == nil || !strings.Contains(err.Error(), "settled") || strings.Contains(err.Error(), "line 3") != named || !named && strings.Contains(err.Error(), "line ") {
			t.Errorf("%q: %v", written, err)
		}
	}
}

// TestAMappingOfInitLuaIsToldWhereItsActionWent as a setting is, since only the ones in yaml are taken over.
func TestAMappingOfInitLuaIsToldWhereItsActionWent(t *testing.T) {
	for action, want := range map[string]string{
		"terminal.overlay": "terminal.overlay is now the key packages.rift.scratch_key, or the action command.terminal",
		"terminal.side":    "terminal.side is now the key packages.rift.side_key, or the action command.terminal",
		"terminal.none":    "unknown action terminal.none",
	} {
		if got := UnknownAction(action).Error(); got != want {
			t.Errorf("%s: %s", action, got)
		}
	}
}
