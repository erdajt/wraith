package config

import (
	"cmp"
	"fmt"
)

type Palette struct {
	UserBG      string `json:"user_bg,omitempty" yaml:"user_bg,omitempty"`
	HintQuit    string `json:"hint_quit,omitempty" yaml:"hint_quit,omitempty"`
	HintRefresh string `json:"hint_refresh,omitempty" yaml:"hint_refresh,omitempty"`
	HintCancel  string `json:"hint_cancel,omitempty" yaml:"hint_cancel,omitempty"`
	Variable    string `json:"variable,omitempty" yaml:"variable,omitempty"`
	BG          string `json:"bg" yaml:"bg"`
	FG          string `json:"fg" yaml:"fg"`
	Muted       string `json:"muted" yaml:"muted"`
	Accent      string `json:"accent" yaml:"accent"`
	Second      string `json:"second" yaml:"second"`
	Border      string `json:"border" yaml:"border"`
	Warn        string `json:"warn" yaml:"warn"`
	Tips        bool   `json:"-" yaml:"-"`
	Ink         string `json:"-" yaml:"-"`
}

// BuiltinThemes returns the built-in named color palettes.
func BuiltinThemes() map[string]Palette {
	return map[string]Palette{
		"rose-pine": {
			Variable: "#73f5bd", BG: "#191724", FG: "#e0def4",
			Muted: "#908caa", Accent: "#c4a7e7", Second: "#ebbcba",
			Border: "#403d52", Warn: "#f6c177",
			HintQuit: "#f38ba8", HintRefresh: "#89b4fa", HintCancel: "#f9e2af",
		},
		"dracula": {
			Variable: "#73f5bd", BG: "#282a36", FG: "#f8f8f2",
			Muted: "#6272a4", Accent: "#bd93f9", Second: "#ff79c6",
			Border: "#44475a", Warn: "#ffb86c",
			HintQuit: "#f38ba8", HintRefresh: "#89b4fa", HintCancel: "#f9e2af",
		},
		"everforest": {
			Variable: "#73f5bd", BG: "#2d353b", FG: "#d3c6aa",
			Muted: "#859289", Accent: "#a7c080", Second: "#7fbbb3",
			Border: "#475258", Warn: "#dbbc7f",
			HintQuit: "#f38ba8", HintRefresh: "#89b4fa", HintCancel: "#f9e2af",
		},
		"nord": {
			Variable: "#73f5bd", BG: "#2e3440", FG: "#eceff4",
			Muted: "#81a1c1", Accent: "#88c0d0", Second: "#b48ead",
			Border: "#4c566a", Warn: "#ebcb8b",
			HintQuit: "#f38ba8", HintRefresh: "#89b4fa", HintCancel: "#f9e2af",
		},
		"catppuccin-mocha": {
			Variable: "#73f5bd", BG: "#1e1e2e", FG: "#cdd6f4",
			Muted: "#a6adc8", Accent: "#cba6f7", Second: "#89b4fa",
			Border: "#45475a", Warn: "#fab387",
			HintQuit: "#f38ba8", HintRefresh: "#89b4fa", HintCancel: "#f9e2af",
		},
		"phosphor": {
			Variable: "#73f5bd", BG: "#101419", FG: "#d8e4df",
			Muted: "#788b87", Accent: "#73f5bd", Second: "#bb9aff",
			Border: "#354743", Warn: "#ffb86b",
			HintQuit: "#f38ba8", HintRefresh: "#89b4fa", HintCancel: "#f9e2af",
		},
		"tokyo": {
			Variable: "#73f5bd", BG: "#161822", FG: "#c0caf5",
			Muted: "#737ca6", Accent: "#7aa2f7", Second: "#bb9af7",
			Border: "#353b5a", Warn: "#e0af68",
			HintQuit: "#f38ba8", HintRefresh: "#89b4fa", HintCancel: "#f9e2af",
		},
		"ember": {
			Variable: "#73f5bd", BG: "#1b1515", FG: "#f0ded3",
			Muted: "#aa8b82", Accent: "#ffb454", Second: "#f47c91",
			Border: "#55403a", Warn: "#ff6969",
			HintQuit: "#f38ba8", HintRefresh: "#89b4fa", HintCancel: "#f9e2af",
		},
		"ice": {
			Variable: "#73f5bd", BG: "#10191f", FG: "#d8eff5",
			Muted: "#7195a3", Accent: "#76e4f7", Second: "#adbaff",
			Border: "#304b58", Warn: "#ffb8a3",
			HintQuit: "#f38ba8", HintRefresh: "#89b4fa", HintCancel: "#f9e2af",
		},
		"mono": {
			Variable: "#73f5bd", BG: "#151515", FG: "#e0e0e0",
			Muted: "#888888", Accent: "#ffffff", Second: "#bcbcbc",
			Border: "#444444", Warn: "#eeeeee",
			HintQuit: "#f38ba8", HintRefresh: "#89b4fa", HintCancel: "#f9e2af",
		},
	}
}

// terminalPalette draws with the colors the terminal has itself, which the user can read on a dark and a light one.
var terminalPalette = Palette{
	BG: defaultColor, FG: defaultColor, Muted: "8", Accent: "6", Second: "5", Border: "8", Warn: "3",
	Variable: "2", HintQuit: "1", HintRefresh: "4", HintCancel: "3",
}

// Palette resolves the selected palette, which is the terminal's own while nobody has registered that theme. what a
// palette leaves out comes from its other colors.
func (c Config) Palette() Palette {
	p, ok := c.Themes[c.Theme]
	if !ok {
		if p, ok = BuiltinThemes()[c.Theme]; !ok {
			p = terminalPalette
		}
	}

	p.Tips = c.Tips
	p.Variable = cmp.Or(p.Variable, p.Accent)
	p.HintQuit = cmp.Or(p.HintQuit, p.Warn)
	p.HintRefresh = cmp.Or(p.HintRefresh, p.Second)
	p.HintCancel = cmp.Or(p.HintCancel, p.Warn)
	p.UserBG = cmp.Or(p.UserBG, Mix(p.BG, p.Border, 1, 2))

	// ink is what text on a color is drawn in. the terminal's background is no color of its own to draw with.
	p.Ink = p.BG
	if p.BG == defaultColor {
		p.Ink = "0"
	}
	if c.Appearance.Background == "inherit" {
		p.BG = ""
	}
	return p
}

// Inherits reports whether what stands behind everything is the terminal's own background.
func (p Palette) Inherits() bool { return p.BG == "" || p.BG == defaultColor }

// Validate checks the colors of a palette. name is the theme an error speaks of.
func (p Palette) Validate(name string) error {
	for key, value := range map[string]string{"user_bg": p.UserBG, "variable": p.Variable, "hint_quit": p.HintQuit, "hint_refresh": p.HintRefresh, "hint_cancel": p.HintCancel} {
		if value != "" && !ValidColor(value) {
			return fmt.Errorf("theme %s: %s must be #rrggbb, default or 0 to 15", name, key)
		}
	}
	for _, v := range []string{p.BG, p.FG, p.Muted, p.Accent, p.Second, p.Border, p.Warn} {
		if !ValidColor(v) {
			return fmt.Errorf("theme %s needs bg, fg, muted, accent, second, border and warn as #rrggbb, default or 0 to 15", name)
		}
	}
	return nil
}

// validateThemes checks palette names and colors.
func (c Config) validateThemes() error {
	for name, p := range c.Themes {
		if name == "" {
			return fmt.Errorf("theme name is empty")
		}
		if err := p.Validate(name); err != nil {
			return err
		}
	}

	return nil
}
