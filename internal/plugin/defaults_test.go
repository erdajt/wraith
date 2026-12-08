package plugin

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/erdajt/wraith/internal/config"
)

// TestDefaultModulesAreSetUpUnlessInitLoadedThem leaves a module the user configured alone and survives one that fails.
func TestDefaultModulesAreSetUpUnlessInitLoadedThem(t *testing.T) {
	root := t.TempDir()
	for path, source := range map[string]string{
		"lua/extra/init.lua":  `return {setup=function(opts) wraith.commands.create(opts and "configured" or "defaulted",function() end) end}`,
		"lua/broken/init.lua": `return {setup=function() error("cannot start") end}`,
	} {
		path = filepath.Join(root, path)
		if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(source), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	options := Options{Defaults: []string{"broken", "extra"}, Packages: []PackageRoot{{Directory: root, Namespaces: []string{"extra", "broken"}}}}
	for source, command := range map[string]string{"": "defaulted", `require("extra").setup({})`: "configured"} {
		directory := t.TempDir()
		if source != "" {
			if err := os.WriteFile(filepath.Join(directory, "init.lua"), []byte(source), 0o600); err != nil {
				t.Fatal(err)
			}
		}
		runtime, err := OpenWithOptions(t.Context(), directory, config.Default(), nil, options)
		if err != nil {
			t.Fatal(err)
		}
		manifest := runtime.Manifest()
		runtime.Close()
		names := []string{}
		for _, registered := range manifest.Commands {
			names = append(names, registered.Name)
		}
		if !slices.Equal(names, []string{command}) {
			t.Fatalf("init %q left commands %v, want %s", source, names, command)
		}
		if len(manifest.Diagnostics) != 1 || !strings.Contains(manifest.Diagnostics[0], "broken: ") || !strings.Contains(manifest.Diagnostics[0], "cannot start") {
			t.Fatalf("a failing default was not reported: %v", manifest.Diagnostics)
		}
	}
}
