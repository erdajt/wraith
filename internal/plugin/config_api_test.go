package plugin

import (
	"os"
	"path/filepath"
	"slices"
	"testing"

	"github.com/erdajt/wraith/internal/config"
)

func TestLuaConfigUsesRealExpressionsAndDetachedSettings(t *testing.T) {
	dir := t.TempDir()
	source := `
local c = wraith.config.get()
c.context = 12
wraith.config.setup({context = 32 * 1024, appearance = {background = "inherit"}})
assert(wraith.config.get("context") == 32768)
assert(wraith.config.get("appearance.mouse"))
local colors = wraith.config.get("themes")
colors.custom = {bg="#101010", fg="#eeeeee", muted="#888888", accent="#00ff00", second="#ff00ff", border="#444444", warn="#ff8800"}
wraith.config.setup({themes = colors, theme = "custom"})
assert(wraith.config.get("execution.file_history_bytes") == 16 * 1024 * 1024)
assert(wraith.config.get("execution.file_history_records") == 128)
wraith.config.setup({execution = {file_history_bytes = 8 * 1024 * 1024, file_history_records = 64}})
for path, now in pairs({ mode = "packages.approval.mode", auto_share = "packages.approval.share", command_timeout = "packages.command.timeout", foreground_wait = "packages.command.wait" }) do
	for _, call in ipairs({
		function() wraith.config.setup({ execution = { [path] = "auto" } }) end,
		function() wraith.config.set("execution." .. path, "auto") end,
		function() wraith.config.get("execution." .. path) end,
	}) do
		local ok, why = pcall(call)
		assert(not ok and tostring(why):find(now, 1, true), tostring(why))
	end
end
`
	if err := os.WriteFile(filepath.Join(dir, "init.lua"), []byte(source), 0600); err != nil {
		t.Fatal(err)
	}
	base := config.Default()
	r, err := openAt(t.Context(), dir, base, nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(r.Close)
	got := r.Manifest().Config
	if got.Context != 32768 || got.Theme != "custom" || got.Appearance.Background != "inherit" || !got.Appearance.Mouse || base.Context != 0 || got.Execution.FileHistoryBytes != 8<<20 || got.Execution.FileHistoryRecords != 64 {
		t.Fatalf("unexpected effective configuration: %+v", got)
	}
	got.Themes["custom"] = config.Palette{}
	if r.Manifest().Config.Themes["custom"].BG != "#101010" {
		t.Fatal("manifest shared mutable configuration")
	}
}

// TestAPackageBringsPalettesWithoutChoosingOne while init.lua runs: only a choice stands over the one of config.yaml.
func TestAPackageBringsPalettesWithoutChoosingOne(t *testing.T) {
	const colors = `{ bg = "#101010", fg = "default", muted = "8", accent = "6", second = "5", border = "8", warn = "3" }`
	for source, overridden := range map[string]bool{
		`wraith.theme.register("mine", ` + colors + `)`:                          false,
		`wraith.theme.register("mine", ` + colors + `) wraith.theme.use("mine")`: true,
	} {
		m := openTestRuntime(t, source).Manifest()
		if _, there := m.Config.Themes["mine"]; !there || slices.Contains(m.Overridden, "theme") != overridden || slices.Contains(m.Overridden, "themes") {
			t.Errorf("%s: %v overrides %v", source, m.Config.Themes, m.Overridden)
		}
	}
	openTestRuntime(t, `
assert(wraith.capabilities.themes)
for _, wrong in ipairs({ { "", `+colors+` }, { "short", { bg = "#101010" } }, { "other", { bg = "red" } }, { "more", { colour = "#101010" } } }) do
	assert(not pcall(wraith.theme.register, wrong[1], wrong[2]))
end
local ok, why = pcall(wraith.theme.use, "mine", { save = true })
assert(not ok and tostring(why):find("from a callback", 1, true), why)
assert(next(wraith.config.get("themes")) == nil)`)
}

// TestAPaletteOfTheUserStaysAsTheyWroteIt when a package brings one of that name, and init.lua may still change it.
func TestAPaletteOfTheUserStaysAsTheyWroteIt(t *testing.T) {
	c := config.Default()
	c.Themes = map[string]config.Palette{"dusk": {BG: "#101010", FG: "#eeeeee", Muted: "8", Accent: "#111111", Second: "5", Border: "8", Warn: "3"}}
	directory := t.TempDir()
	for source, want := range map[string]string{
		`package.preload.colors = function() return { setup = function() paint() end } end wraith.plugins.load("colors")`: "#111111",
		`paint()`: "#222222",
	} {
		source = `function paint() wraith.theme.register("dusk", { bg = "0", fg = "7", muted = "8", accent = "#222222", second = "5", border = "8", warn = "3" }) end ` + source
		if err := os.WriteFile(filepath.Join(directory, "init.lua"), []byte(source), 0o600); err != nil {
			t.Fatal(err)
		}
		r, err := OpenWithOptions(t.Context(), directory, c, nil, Options{})
		if err != nil {
			t.Fatal(err)
		}
		defer r.Close()
		if got := r.Manifest().Config.Themes["dusk"].Accent; got != want {
			t.Errorf("%s is drawn in %s", source, got)
		}
	}
}
