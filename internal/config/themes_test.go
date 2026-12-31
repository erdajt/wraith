package config

import (
	"os"
	"testing"
)

// dusk is a whole palette with nothing optional in it.
var dusk = Palette{BG: "#191724", FG: "#e0def4", Muted: "#908caa", Accent: "#c4a7e7", Second: "#ebbcba", Border: "#403d52", Warn: "#f6c177"}

func TestCustomThemesRoundTripAndValidate(t *testing.T) {
	c := Default()

	custom := dusk
	custom.Accent = "#123456"
	c.Themes = map[string]Palette{"mine": custom}
	c.Theme = "mine"
	path := File(t.TempDir())

	if err := Save(path, c); err != nil {
		t.Fatal(err)
	}

	got, err := Load(path)
	if err != nil || got.Palette().Accent != "#123456" {
		t.Fatalf("custom theme lost: %v", err)
	}

	custom.Warn = "invalid"
	c.Themes["mine"] = custom

	if c.Validate() == nil {
		t.Fatal("invalid theme accepted")
	}
}

func TestHintColorsSupportExistingAndCustomPalettes(t *testing.T) {
	c := Default()
	custom := dusk
	c.Themes, c.Theme = map[string]Palette{"custom": custom}, "custom"

	if err := c.Validate(); err != nil {
		t.Fatal(err)
	}

	p := c.Palette()
	if p.HintQuit == "" || p.HintRefresh == "" || p.HintCancel == "" {
		t.Fatal("existing palette lost hint defaults")
	}

	custom.HintQuit, custom.HintRefresh, custom.HintCancel = "#aa1122", "#2233bb", "#ddcc33"
	c.Themes["custom"] = custom
	path := File(t.TempDir())

	if err := Save(path, c); err != nil {
		t.Fatal(err)
	}

	got, err := Load(path)
	if err != nil {
		t.Fatal(err)
	}
	if p := got.Palette(); p.HintQuit != custom.HintQuit || p.HintRefresh != custom.HintRefresh || p.HintCancel != custom.HintCancel {
		t.Fatal("custom hint colors did not survive save and load")
	}

	for _, field := range []*string{&custom.HintQuit, &custom.HintRefresh, &custom.HintCancel} {
		previous := *field
		*field = "invalid"
		c.Themes["custom"] = custom

		if c.Validate() == nil {
			t.Fatal("invalid hint color accepted")
		}

		*field = previous
	}
}

// TestAPaletteOfTheTerminalsColorsIsWhole without a color of another theme in it, whatever stands behind it.
func TestAPaletteOfTheTerminalsColorsIsWhole(t *testing.T) {
	c := Default()
	c.Themes = map[string]Palette{"mine": {BG: "default", FG: "default", Muted: "8", Accent: "6", Second: "5", Border: "8", Warn: "3"}}
	c.Theme = "mine"
	if err := c.Validate(); err != nil {
		t.Fatal(err)
	}
	p := c.Palette()
	if p.Ink != "0" || p.UserBG != "" || p.Variable != "6" || p.HintQuit != "3" || p.HintRefresh != "5" || p.HintCancel != "3" || !p.Inherits() {
		t.Fatalf("resolved to %+v", p)
	}
	c.Appearance.Background = "inherit"
	if p := c.Palette(); p.BG != "" || p.Ink != "0" {
		t.Fatalf("inherited as %+v", p)
	}
}

// TestAThemeNobodyHasIsNoError and is drawn in the terminal's colors, as no theme is.
func TestAThemeNobodyHasIsNoError(t *testing.T) {
	for _, name := range []string{"", "gone"} {
		c := Default()
		c.Theme = name
		if err := c.Validate(); err != nil {
			t.Fatal(err)
		}
		if p := c.Palette(); p.Accent != "6" || p.Variable != "2" || p.HintQuit != "1" || p.HintRefresh != "4" || p.Ink != "0" || p.UserBG != "" {
			t.Errorf("%q is %+v", name, p)
		}
	}
}

// TestAThemeNobodyChoseIsNone in a file of an older build, which named phosphor for everyone. a theme that was chosen
// keeps its name, and so does a palette of the user that is called like that.
func TestAThemeNobodyChoseIsNone(t *testing.T) {
	const own = "themes:\n  phosphor: {bg: '#101010', fg: '#eeeeee', muted: '8', accent: '#73f5bd', second: '5', border: '8', warn: '3'}\n"
	for text, want := range map[string]string{
		"version: 5\ntheme: phosphor\n":       "",
		"version: 1\ntheme: phosphor\n":       "",
		"version: 5\ntheme: phosphor\n" + own: "phosphor",
		"version: 5\ntheme: rose-pine\n":      "rose-pine",
		"version: 6\ntheme: phosphor\n":       "phosphor",
		"version: 5\nthreads: 4\n":            "",
	} {
		path := File(t.TempDir())
		if err := os.WriteFile(path, []byte(text), 0o600); err != nil {
			t.Fatal(err)
		}
		c, err := Load(path)
		if err != nil || c.Theme != want {
			t.Fatalf("%q draws in %q: %v", text, c.Theme, err)
		}
		if accent := c.Palette().Accent; (accent == "#73f5bd") != (len(c.Themes) == 1) {
			t.Errorf("%q has the accent %s", text, accent)
		}
		if err := Save(path, c); err != nil {
			t.Fatal(err)
		}
		if again, err := Load(path); err != nil || again.Theme != want || again.Version != 7 {
			t.Errorf("%q was saved as %q: %v", text, again.Theme, err)
		}
	}
}
