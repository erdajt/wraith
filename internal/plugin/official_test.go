package plugin

import (
	"os"
	"path/filepath"
	"slices"
	"testing"

	"github.com/erdajt/wraith/internal/config"
)

// TestShippedPackagesAreReportedToLua hands a manager what the release ships and the problems met preparing it.
func TestShippedPackagesAreReportedToLua(t *testing.T) {
	directory := t.TempDir()
	source := `assert(wraith.capabilities.plugins_official)
local shipped = wraith.plugins.official()
assert(#shipped == 1 and shipped[1].name == "tools" and shipped[1].source == "https://example.com/tools.git")
assert(shipped[1].directory == "/shipped/tools" and shipped[1].module == "wraith.tools")
shipped[1].name = "changed"
assert(wraith.plugins.official()[1].name == "tools")`
	if err := os.WriteFile(filepath.Join(directory, "init.lua"), []byte(source), 0o600); err != nil {
		t.Fatal(err)
	}
	options := Options{
		Official:    []OfficialPackage{{Name: "tools", Source: "https://example.com/tools.git", Directory: "/shipped/tools", Module: "wraith.tools"}},
		Diagnostics: []string{"shipped package left out: other"},
	}
	runtime, err := OpenWithOptions(t.Context(), directory, config.Default(), nil, options)
	if err != nil {
		t.Fatal(err)
	}
	defer runtime.Close()
	if found := runtime.Manifest().Diagnostics; !slices.Equal(found, options.Diagnostics) {
		t.Fatalf("the host's startup problem was not shown with lua's own: %q", found)
	}
}
