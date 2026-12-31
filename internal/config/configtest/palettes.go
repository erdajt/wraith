// Package configtest gives tests colors they can tell apart from those of the terminal.
package configtest

import "github.com/erdajt/wraith/internal/config"

// Palettes are a few themes as packages register them, one of them of greys alone.
func Palettes() map[string]config.Palette {
	return map[string]config.Palette{
		"phosphor": {
			Variable: "#73f5bd", BG: "#101419", FG: "#d8e4df",
			Muted: "#788b87", Accent: "#73f5bd", Second: "#bb9aff",
			Border: "#354743", Warn: "#ffb86b",
			HintQuit: "#f38ba8", HintRefresh: "#89b4fa", HintCancel: "#f9e2af",
		},
		"rose-pine": {
			Variable: "#73f5bd", BG: "#191724", FG: "#e0def4",
			Muted: "#908caa", Accent: "#c4a7e7", Second: "#ebbcba",
			Border: "#403d52", Warn: "#f6c177",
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
		"everforest": {
			Variable: "#73f5bd", BG: "#2d353b", FG: "#d3c6aa",
			Muted: "#859289", Accent: "#a7c080", Second: "#7fbbb3",
			Border: "#475258", Warn: "#dbbc7f",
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

// Themed is the default configuration with these palettes, drawn in one of them.
func Themed() config.Config {
	c := config.Default()
	c.Themes, c.Theme = Palettes(), "phosphor"
	return c
}
