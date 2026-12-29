package config

import (
	"fmt"
	"os"
	"path/filepath"
	"testing"
)

func TestNumericSettingsRejectNonfiniteValues(t *testing.T) {
	for _, setting := range []struct{ name, format, low, high string }{
		{"temperature", "temperature: %s\n", "0", "2"},
		{"threshold", "compact:\n  threshold: %s\n", "0.5", "0.95"},
		{"overlay_width", "terminal:\n  overlay_width: %s\n", "0.3", "0.95"},
		{"overlay_height", "terminal:\n  overlay_height: %s\n", "0.3", "0.95"},
		{"split_width", "terminal:\n  split_width: %s\n", "0.25", "0.7"},
	} {
		t.Run(setting.name, func(t *testing.T) {
			path := filepath.Join(t.TempDir(), "config.yaml")
			for _, value := range []string{".nan", ".inf", "-.inf", setting.low, setting.high} {
				if err := os.WriteFile(path, []byte(fmt.Sprintf(setting.format, value)), 0600); err != nil {
					t.Fatal(err)
				}
				_, err := Load(path)
				valid := value == setting.low || value == setting.high
				if (err == nil) != valid {
					t.Fatalf("value %s: %v", value, err)
				}
			}
		})
	}
}

func TestProviderExtraMustBeJSONEncodable(t *testing.T) {
	for _, value := range []string{"{nested: [.nan]}", "{nested: [.inf]}", "{nested: {true: value}}"} {
		t.Run(value, func(t *testing.T) {
			path := filepath.Join(t.TempDir(), "config.yaml")
			input := "providers:\n  ollama:\n    kind: ollama\n    extra: " + value + "\n"
			if err := os.WriteFile(path, []byte(input), 0600); err != nil {
				t.Fatal(err)
			}
			if _, err := Load(path); err == nil {
				t.Fatal("accepted extra values that cannot enter a provider request")
			}
		})
	}

	c := Default()
	p := c.Providers["ollama"]
	p.Extra = map[string]any{"nested": []any{true, 0.5, "value", nil}}
	c.Providers["ollama"] = p
	if err := c.Validate(); err != nil {
		t.Fatalf("valid json values rejected: %v", err)
	}
}

func TestConfigRoundTripAndPermissions(t *testing.T) {
	p := filepath.Join(t.TempDir(), "config.json")
	c, err := Load(p)
	if err != nil {
		t.Fatal(err)
	}

	c.Editor = []string{"nvim", "-u", "NONE"}
	c.Theme = "ember"

	if err = Save(p, c); err != nil {
		t.Fatal(err)
	}

	got, err := Load(p)
	if err != nil {
		t.Fatal(err)
	}

	if got.Editor[2] != "NONE" || got.Theme != "ember" {
		t.Fatalf("config lost fields: %+v", got)
	}

	info, _ := os.Stat(p)
	if info.Mode().Perm() != 0o600 {
		t.Fatalf("permissions: %v", info.Mode())
	}
}

func TestRejectInvalidConfig(t *testing.T) {
	tests := map[string]func(*Config){
		"budget":            func(c *Config) { c.ReplyLimit = -1 },
		"threshold":         func(c *Config) { c.Compact.Threshold = 1.2 },
		"editor":            func(c *Config) { c.Editor = nil },
		"host":              func(c *Config) { c.Host = "file:///etc/passwd" },
		"keys":              func(c *Config) { c.Keys["send"] = c.Keys["quit"] },
		"preview key":       func(c *Config) { c.Keys["preview_reject"] = c.Keys["output_follow"] },
		"preview cancel":    func(c *Config) { c.Keys["preview_reject"] = "ctrl+c" },
		"empty preview key": func(c *Config) { c.Keys["preview_reject"] = "" },
		"duplicate preview": func(c *Config) { c.Keys["preview_revise"] = c.Keys["preview_reject"] },
		"empty revise":      func(c *Config) { c.Keys["preview_revise"] = "" },
		"revise cancel":     func(c *Config) { c.Keys["preview_revise"] = "ctrl+c" },
		"thinking":          func(c *Config) { c.Thinking = "extreme" },
	}

	for name, change := range tests {
		t.Run(name, func(t *testing.T) {
			c := Default()
			change(&c)

			if c.Validate() == nil {
				t.Fatal("accepted invalid config")
			}
		})
	}
}

func TestUnknownConfigFieldsFail(t *testing.T) {
	p := filepath.Join(t.TempDir(), "config.json")
	if err := os.WriteFile(p, []byte(`{"verison":1}`), 0o600); err != nil {
		t.Fatal(err)
	}

	if _, err := Load(p); err == nil {
		t.Fatal("accepted misspelled field")
	}
}

func TestRejectMalformedTrailingData(t *testing.T) {
	for _, suffix := range []string{"false", "{", "garbage"} {
		path := filepath.Join(t.TempDir(), "config.json")
		if err := os.WriteFile(path, []byte(`{"version":1}`+suffix), 0600); err != nil {
			t.Fatal(err)
		}

		if _, err := Load(path); err == nil {
			t.Fatalf("accepted trailing %q", suffix)
		}
	}
}

func TestContextHasNoApplicationCeiling(t *testing.T) {
	for _, size := range []int{1, 8192, 32768, 1000000} {
		c := Default()
		c.Context = size

		if err := c.Validate(); err != nil {
			t.Fatalf("context %d: %v", size, err)
		}
	}

	c := Default()
	if c.Context = -1; c.Validate() == nil {
		t.Fatal("accepted a negative context")
	}
}

func TestExecutionLimitsValidateAndSurvivePartialConfig(t *testing.T) {
	for _, input := range []string{
		`{"execution":{"capture_bytes":65535}}`, `{"execution":{"capture_bytes":268435457}}`, `{"execution":{"tail_bytes":4095}}`, `{"execution":{"capture_bytes":65536,"tail_bytes":1048576}}`,
		`{"execution":{"file_history_bytes":0}}`, `{"execution":{"file_history_bytes":33554433}}`,
		`{"execution":{"file_history_records":0}}`, `{"execution":{"file_history_records":513}}`,
		`{"execution":{"max_jobs":0}}`, `{"execution":{"max_jobs":33}}`,
		`{"execution":{"tool_calls":-1}}`, `{"execution":{"tool_calls":1001}}`, `{"execution":{"max_steps":0}}`, `{"execution":{"max_reads":"many"}}`,
		`{"execution":{"command_timeout":"0s"}}`, `{"execution":{"command_timeout":"never"}}`,
		`{"execution":{"foreground_wait":"0s"}}`, `{"execution":{"foreground_wait":"soon"}}`, `{"execution":{"foreground_wait":""}}`,
	} {
		t.Run(input, func(t *testing.T) {
			path := filepath.Join(t.TempDir(), "config.json")
			if err := os.WriteFile(path, []byte(input), 0600); err != nil {
				t.Fatal(err)
			}

			if _, err := Load(path); err == nil {
				t.Fatal("invalid execution limits accepted")
			}
		})
	}

	path := filepath.Join(t.TempDir(), "config.json")
	if err := os.WriteFile(path, []byte(`{"execution":{"mode":"blocks"}}`), 0600); err != nil {
		t.Fatal(err)
	}

	c, err := Load(path)
	if err != nil || c.Execution.MaxJobs != 4 || c.Execution.ToolCalls != 150 || c.Execution.CommandTimeout != "10m" || c.Execution.ForegroundWait != "2m" || c.Execution.FileHistoryBytes != 16<<20 || c.Execution.FileHistoryRecords != 128 {
		t.Fatalf("old config lost defaults: %+v %v", c.Execution, err)
	}
}

func TestFileHistoryLimitsRoundTripAtInclusiveBounds(t *testing.T) {
	for _, limits := range [][2]int{{1, 1}, {32 << 20, 512}} {
		path := filepath.Join(t.TempDir(), "config.yaml")
		c := Default()
		c.Execution.FileHistoryBytes, c.Execution.FileHistoryRecords = limits[0], limits[1]
		if err := Save(path, c); err != nil {
			t.Fatal(err)
		}
		loaded, err := Load(path)
		if err != nil || loaded.Execution.FileHistoryBytes != limits[0] || loaded.Execution.FileHistoryRecords != limits[1] {
			t.Fatalf("inclusive history limits did not survive reload: %v", err)
		}
	}
}

func TestEnvironmentScopePersistsAndRejectsUnknownValues(t *testing.T) {
	for _, scope := range []string{"conversation", "directory", "global"} {
		t.Run(scope, func(t *testing.T) {
			path := filepath.Join(t.TempDir(), "config.yaml")
			c := Default()
			c.Environment.Scope = scope

			if err := Save(path, c); err != nil {
				t.Fatal(err)
			}

			loaded, err := Load(path)
			if err != nil || loaded.Environment.Scope != scope {
				t.Fatalf("scope not persisted: %q, %v", loaded.Environment.Scope, err)
			}
		})
	}

	c := Default()
	if c.Environment.Scope != "directory" {
		t.Fatal("directory is not the default")
	}

	c.Environment.Scope = "unknown"

	if c.Validate() == nil {
		t.Fatal("unknown scope accepted")
	}
}

// TestSavedAgentModeLoadsAsManual keeps a file written before the mode was renamed working.
func TestSavedAgentModeLoadsAsManual(t *testing.T) {
	path := filepath.Join(t.TempDir(), "config.yaml")
	if err := os.WriteFile(path, []byte("execution:\n  mode: agent\n"), 0600); err != nil {
		t.Fatal(err)
	}
	c, err := Load(path)
	if err != nil || c.Execution.Mode != "manual" || c.Execution.Protocol() != "agent" {
		t.Fatalf("a saved agent mode did not load as manual: %q %v", c.Execution.Mode, err)
	}
	c.Execution.Mode = "blocks"
	if c.Execution.Protocol() != "blocks" {
		t.Fatal("blocks mode is not the blocks protocol")
	}
	c.Execution.Mode = "auto"
	if c.Validate() != nil || c.Execution.Protocol() != "agent" {
		t.Fatal("auto mode cannot be saved, or does not drive the steps")
	}
	for _, mode := range []string{"agent", "dangerous", ""} {
		c.Execution.Mode = mode
		if c.Validate() == nil {
			t.Fatalf("mode %q was accepted as a saved mode", mode)
		}
	}
}
