package config

import (
	"os"
	"testing"
)

func TestUserPresentationDefaultsAndExplicitFalse(t *testing.T) {
	for _, setting := range []string{"", "appearance:\n  activity_shine: false\n  response_status: false\n  user_highlight: false\n  latest_user: false\n  mouse_auto_copy: false\n"} {
		path := File(t.TempDir())
		if err := os.WriteFile(path, []byte("version: 4\n"+setting), 0600); err != nil {
			t.Fatal(err)
		}
		c, err := Load(path)
		if err != nil || c.Appearance.ActivityShine != (setting == "") || c.Appearance.ResponseStatus != (setting == "") || c.Appearance.UserHighlight != (setting == "") || c.Appearance.LatestUser != (setting == "") || c.Appearance.MouseAutoCopy != (setting == "") {
			t.Fatalf("load: %+v %v", c.Appearance, err)
		}
		if err := Save(path, c); err != nil {
			t.Fatal(err)
		}
		got, err := Load(path)
		if err != nil || got.Appearance.ActivityShine != c.Appearance.ActivityShine || got.Appearance.ResponseStatus != c.Appearance.ResponseStatus || got.Appearance.UserHighlight != c.Appearance.UserHighlight || got.Appearance.LatestUser != c.Appearance.LatestUser || got.Appearance.MouseAutoCopy != c.Appearance.MouseAutoCopy {
			t.Fatalf("round trip: %+v %v", got.Appearance, err)
		}
	}
}

func TestUserBackgroundThemeResolution(t *testing.T) {
	c := Default()
	custom := c.Palette()
	custom.BG, custom.Border, custom.UserBG = "#102030", "#304050", ""
	c.Themes, c.Theme = map[string]Palette{"custom": custom}, "custom"
	c.Appearance.Background = "inherit"
	if p := c.Palette(); p.BG != "" || p.UserBG != "#203040" {
		t.Fatalf("inherited midpoint: %+v", p)
	}
	custom.BG, custom.Border = "#f0e0d0", "#d0c0b0"
	c.Themes["custom"] = custom
	if p := c.Palette(); p.UserBG != "#e0d0c0" {
		t.Fatalf("light midpoint: %s", p.UserBG)
	}
	custom.UserBG = "#123456"
	c.Themes["custom"] = custom
	path := File(t.TempDir())
	if err := Save(path, c); err != nil {
		t.Fatal(err)
	}
	got, err := Load(path)
	if err != nil || got.Palette().UserBG != "#123456" {
		t.Fatalf("custom background lost: %v", err)
	}
	custom.UserBG = "invalid"
	c.Themes["custom"] = custom
	if c.Validate() == nil {
		t.Fatal("invalid user background accepted")
	}
}
