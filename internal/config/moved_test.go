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
		share    bool
	}{
		"version: 5\n" + untouched: {packages: packages{}},
		"version: 5\nexecution:\n  mode: auto\n  command_timeout: 1h\n  foreground_wait: 5s\n": {packages: packages{"approval": {"mode": "auto"}, "command": {"timeout": "1h", "wait": "5s"}}},
		"version: 5\nexecution:\n  command_timeout: 48h\n  foreground_wait: 100us\n":           {packages: packages{"command": {"timeout": "24h0m0s", "wait": "1ms"}}},
		"version: 5\nexecution:\n  command_timeout: +1.5h\n  foreground_wait: soon\n":          {packages: packages{"command": {"timeout": "1h30m0s", "wait": "soon"}}},
		"version: 2\nexecution:\n  mode: agent\n  max_steps: 8\n":                              {packages: packages{}},
		"version: 3\nexecution:\n  auto_share: false\n":                                        {packages: packages{}},
		"version: 3\nexecution:\n  auto_share: true\n":                                         {packages: packages{"approval": {"share": "on"}}, share: true},
		"version: 4\nexecution:\n  auto_share: off\n":                                          {packages: packages{"approval": {"share": "off"}}},
		"version: 5\nexecution:\n  auto_share: on\nterminal:\n  share: false\n":                {packages: packages{"approval": {"share": "on"}}},
		"version: 5\nexecution:\n  mode: auto\npackages:\n  approval:\n    mode: blocks\n":     {packages: packages{"approval": {"mode": "blocks"}}},
		"version: 5\nexecution:\n  mode: sometimes\n":                                          {packages: packages{"approval": {"mode": "sometimes"}}},
	} {
		path := File(t.TempDir())
		if err := os.WriteFile(path, []byte(text), 0o600); err != nil {
			t.Fatal(err)
		}
		c, err := Load(path)
		if err != nil || !reflect.DeepEqual(c.Packages, want.packages) || c.Terminal.Share != want.share {
			t.Errorf("%q loaded as %v, shells %v: %v", text, c.Packages, c.Terminal.Share, err)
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

	path := filepath.Join(t.TempDir(), "config.json")
	if err := os.WriteFile(path, []byte(`{"version":4,"execution":{"mode":"blocks","auto_share":true}}`), 0o600); err != nil {
		t.Fatal(err)
	}
	if c, err := Load(path); err != nil || !reflect.DeepEqual(c.Packages, packages{"approval": {"mode": "blocks", "share": "on"}}) || !c.Terminal.Share {
		t.Errorf("json loaded as %v: %v", c.Packages, err)
	}
	if err := os.WriteFile(path, []byte(`{"execution":{"mode":"auto"},"packages":"none"}`), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := Load(path); err == nil {
		t.Error("packages that are none were accepted")
	}
}
