package plugin

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/erdajt/wraith/internal/config"
)

const duskFile = `return { bg = "#010203", fg = "#fafbfc", muted = "8", accent = "#112233", second = "5", border = "8", warn = "3" }`

// themeFolder writes files of a folder of themes and returns it.
func themeFolder(t *testing.T, files map[string]string) string {
	t.Helper()
	directory := t.TempDir()
	for name, source := range files {
		if err := os.WriteFile(filepath.Join(directory, name), []byte(source), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	return directory
}

// TestThemesAreFoundInFoldersAndReadWhenAsked with the palettes of config.yaml and of register before them.
func TestThemesAreFoundInFoldersAndReadWhenAsked(t *testing.T) {
	broken := "error('read without being asked')"
	first := themeFolder(t, map[string]string{"dusk.lua": duskFile, "mine.lua": broken, "late.lua": broken, "readme.md": "", ".hidden.lua": broken})
	second := themeFolder(t, map[string]string{"dusk.lua": broken, "bad-day.lua": broken, "dawn.lua": strings.Replace(duskFile, "#112233", "#445566", 1), "bad.lua": broken})
	c := config.Default()
	mine := config.Palette{BG: "0", FG: "7", Muted: "8", Accent: "1", Second: "5", Border: "8", Warn: "3"}
	c.Themes = map[string]config.Palette{"mine": mine}
	directory := t.TempDir()
	if err := os.Mkdir(filepath.Join(directory, "colors"), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(directory, "colors", "own.lua"), []byte(duskFile), 0o600); err != nil {
		t.Fatal(err)
	}
	source := `assert(wraith.capabilities.theme_paths)
wraith.theme.register("late", { bg = "0", fg = "7", muted = "8", accent = "2", second = "5", border = "8", warn = "3" })
wraith.theme.path("` + first + `", { from = "first" })
wraith.theme.path("` + second + `/", { from = "second" })
wraith.theme.path("` + second + `", { from = "again" })
wraith.theme.path("` + second + `/missing")
local rows = {}
for _, row in ipairs(wraith.theme.list()) do rows[#rows + 1] = row.name .. ":" .. (row.from or "") end
assert(table.concat(rows, " ") == "late: mine: own: dusk:first bad:second bad-day:second dawn:second", table.concat(rows, " "))
assert(wraith.theme.get("dusk").accent == "#112233" and wraith.theme.get("dawn").accent == "#445566")
assert(wraith.theme.get("mine").accent == "1" and wraith.theme.get("late").accent == "2" and wraith.theme.get("own").bg == "#010203")
assert(wraith.theme.get("nobody") == nil)
local none, why = wraith.theme.get("bad")
assert(none == nil and why:find("bad.lua", 1, true), why)
assert(not pcall(wraith.theme.path, "colors"))`
	if err := os.WriteFile(filepath.Join(directory, "init.lua"), []byte(source), 0o600); err != nil {
		t.Fatal(err)
	}
	r, err := openAt(t.Context(), directory, c, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer r.Close()
	m := r.Manifest()
	if file, there := m.ThemeFile("dusk"); !there || file.Path != filepath.Join(first, "dusk.lua") || len(m.Config.Themes) != 2 {
		t.Fatalf("%+v %v", m.Themes, m.Config.Themes)
	}
}

// TestAThemeFileOnlySaysItsColors and one that does more, or never ends, is an error.
func TestAThemeFileOnlySaysItsColors(t *testing.T) {
	sources := map[string]string{
		"syntax":  "return {",
		"nothing": "",
		"short":   `return { bg = "#010203" }`,
		"typo":    strings.Replace(duskFile, "warn", "wern", 1),
		"library": "return require('os')",
		"wraith":  "return wraith.theme",
		"endless": "while true do end",
		"deep":    "local function f() return 1 + f() end return f()",
	}
	files := map[string]string{"dusk.lua": duskFile}
	for name, source := range sources {
		files[name+".lua"] = source
	}
	directory := themeFolder(t, files)
	read := func(name string) (config.Palette, error) {
		return ThemeFile{Name: name, Path: filepath.Join(directory, name+".lua")}.Read()
	}
	if p, err := read("dusk"); err != nil || p.Accent != "#112233" {
		t.Fatalf("%+v %v", p, err)
	}
	began := time.Now()
	for name := range sources {
		if p, err := read(name); err == nil || strings.Contains(err.Error(), "\n") || p != (config.Palette{}) {
			t.Errorf("%s: %+v %v", name, p, err)
		}
	}
	if took := time.Since(began); took > 10*time.Second {
		t.Fatalf("took %s", took)
	}
	if _, err := read("gone"); err == nil {
		t.Fatal("a missing file is no error")
	}
}

// TestAThemeThatNeverEndsHoldsNothingUp in one callback with others like it, and is not run again until it changes.
func TestAThemeThatNeverEndsHoldsNothingUp(t *testing.T) {
	files := map[string]string{"dusk.lua": duskFile}
	for index := range 12 {
		files[fmt.Sprintf("endless%d.lua", index)] = "while true do end"
	}
	directory := themeFolder(t, files)
	r := openTestRuntime(t, `wraith.theme.path("`+directory+`")
wraith.commands.create("read", function()
	local said = {}
	for _, theme in ipairs(wraith.theme.list()) do
		local palette, why = wraith.theme.get(theme.name)
		if palette then said[#said + 1] = theme.name else assert(why:find("does not come to an end", 1, true), why) end
	end
	wraith.notify(table.concat(said, " "))
end)`)
	read := func() string {
		t.Helper()
		m := r.Manifest()
		pending, err := r.Submit(m.Commands[0].Callback, "", nil, m.Config)
		if err != nil {
			t.Fatal(err)
		}
		result := receiveResult(t, pending)
		if result.Err != nil || len(result.Effects) != 1 {
			t.Fatalf("%v %+v", result.Err, result.Effects)
		}
		return result.Effects[0].Argument
	}
	if got := read(); got != "dusk" {
		t.Fatal(got)
	}
	path := filepath.Join(directory, "endless1.lua")
	before, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	keep := func(source string, changed time.Time) {
		t.Helper()
		if err := errors.Join(os.WriteFile(path, []byte(source), 0o600), os.Chtimes(path, changed, changed)); err != nil {
			t.Fatal(err)
		}
	}
	keep(strings.Repeat(" ", len("while true do end")), before.ModTime())
	if got := read(); got != "dusk" {
		t.Fatalf("a file that looks the same was read again: %s", got)
	}
	keep(duskFile, before.ModTime().Add(time.Second))
	if got := read(); got != "dusk endless1" {
		t.Fatalf("a changed file was not read again: %s", got)
	}
}

// TestAFolderOfThemesCanComeLater with the callback that brings it, and goes when that fails.
func TestAFolderOfThemesCanComeLater(t *testing.T) {
	r := openTestRuntime(t, `for name, fails in pairs({ come = false, fail = true }) do
	wraith.commands.create(name, function()
		wraith.theme.path("`+themeFolder(t, map[string]string{"dusk.lua": duskFile})+`")
		assert(not fails)
	end)
end`)
	for _, name := range []string{"fail", "come"} {
		m := r.Manifest()
		command := m.Commands[slices.IndexFunc(m.Commands, func(c Command) bool { return c.Name == name })]
		pending, err := r.Submit(command.Callback, "", nil, m.Config)
		if err != nil {
			t.Fatal(err)
		}
		result := receiveResult(t, pending)
		if comes := name == "come"; (result.Err == nil) != comes || comes && (result.Manifest == nil || len(result.Manifest.Themes) != 1) {
			t.Fatalf("%s: %+v", name, result)
		}
		if len(r.Manifest().Themes) != 0 {
			t.Fatal("a folder that is not accepted yet is there")
		}
	}
}
