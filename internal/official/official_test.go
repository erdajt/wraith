package official_test

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/erdajt/wraith/internal/config"
	"github.com/erdajt/wraith/internal/official"
	"github.com/erdajt/wraith/internal/plugin"
)

// TestAgentsRegisterNothingWhenANameIsTaken leaves a configuration that uses one of the names as it was.
func TestAgentsRegisterNothingWhenANameIsTaken(t *testing.T) {
	root, err := official.Prepare(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	options := plugin.Options{Defaults: official.Modules, Packages: []plugin.PackageRoot{{Directory: root, Namespaces: official.Modules}}}
	for _, taken := range []string{
		`wraith.tools.register("send_message",{description="mine",parameters={type="object"},run=function() end})`,
		`wraith.commands.create("agents",function() end,"mine")`,
	} {
		directory := t.TempDir()
		if err := os.WriteFile(filepath.Join(directory, "init.lua"), []byte(taken), 0o600); err != nil {
			t.Fatal(err)
		}
		runtime, err := plugin.OpenWithOptions(t.Context(), directory, config.Default(), nil, options)
		if err != nil {
			t.Fatal(err)
		}
		manifest := runtime.Manifest()
		runtime.Close()
		mine := 0
		for _, tool := range manifest.Tools {
			if tool.Description != "mine" {
				t.Fatalf("a bundled tool was registered beside %s: %s", taken, tool.Name)
			}
			mine++
		}
		for _, command := range manifest.Commands {
			if command.Description != "mine" {
				t.Fatalf("a bundled command replaced one in %s: %+v", taken, command)
			}
			mine++
		}
		if mine != 1 || len(manifest.Diagnostics) != 1 || !strings.HasPrefix(manifest.Diagnostics[0], "wraith.agents: left out") {
			t.Fatalf("the clash was not reported once: %d %v", mine, manifest.Diagnostics)
		}
	}
}
