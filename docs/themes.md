# themes

wraith has no theme of its own. it draws in the colors of your terminal: the usual text on the usual background, and its cyan, magenta, yellow, green, blue and red for what stands out. secondary text is the usual text drawn faint, so it reads on a dark and on a light background. borders are color 8, which some schemes, such as solarized dark, make the background: they are not seen there without a theme.

a theme is a palette with a name. packages bring them, those in your [first configuration](configuration.md#the-first-configuration) and [others anyone can make](#share-a-theme), and you can [write your own](#a-palette-of-your-own). choose one in `/settings.appearance`, which lists those there are, or by its name:

```text
/set theme dusk
/set theme ""
```

the second goes back to none, as `/set theme none` does. `wraith --theme dusk` draws one start in another theme. the cursor, selection, search matches, thinking, menus and the welcome icon use the palette. the package `themes` adds the command `/theme`, a page with a sample of each.

the first configuration lists eleven repositories with fifty themes in `lua/plugins/colorschemes.lua`: rosé pine, tokyo night, catppuccin, dracula, nord, nightfox, github, eldritch, zenbones, everforest and the palettes wraith once had, [each with its variants](https://github.com/erdajt/themes.wraith#packages-with-themes). their colors are those of the neovim plugins of the same names. Shroud installs them at the first start, which needs a network. take out the lines you do not want. a configuration from before has no such list: copy the lines, or run `/shroud add erdajt/rose-pine.wraith`.

each theme is a file. wraith knows it by the name of the file. a start reads only the one in use, so the others cost nothing; `/theme` reads them when it opens, for their samples. the chosen one is there with the first frame.

a theme that is not there is no error, and neither is a broken file of one you do not use. when the chosen one cannot be read, wraith says why once and draws in the terminal's colors. the colors shown last stay while packages load. when none of them brought it, wraith says so once and draws in the terminal's colors until one does.

before version 6 of `config.yaml` ten palettes were built in, and every file named one of them, `phosphor`. that name in an older file counts as no choice and becomes none. another name stays. `tokyo` has a new name, `/theme tokyonight-night`. a file that you edit yourself keeps its old version, so set `version: 7` in it when you choose `phosphor` there.

## a palette of your own

a palette requires seven quoted colors: `#rrggbb`, `default` or `0` to `15`, the last two for the colors of the terminal itself. optional user-message and hint colors are shown below:

```yaml
theme: dusk
themes:
  dusk:
    bg: '#15131d'
    fg: '#eee8f5'
    muted: '#9a8fa8'
    accent: '#c5a5ff'
    second: '#80dfce'
    border: '#42384e'
    warn: '#ffc28b'
    user_bg: '#2b2535'
    hint_quit: '#f38ba8'
    hint_refresh: '#89b4fa'
    hint_cancel: '#f9e2af'
```

the same palette can be a file of its own, `~/.config/wraith/colors/dusk.lua`, which `/reload` finds:

```lua
return {
  bg = "#15131d",
  fg = "#eee8f5",
  muted = "#9a8fa8",
  accent = "#c5a5ff",
  second = "#80dfce",
  border = "#42384e",
  warn = "#ffc28b",
}
```

where a name is there more than once, `config.yaml` comes first, then what lua registered, then your `colors`, then the packages in their order.

`bg` and `fg` set the main surface and text. `muted` colors secondary text and expanded thinking. `accent` drives the cursor and primary actions; `second` colors visual selections. `warn` is used for search matches and warnings. a palette here stays as you wrote it, also when a package registers a theme of the same name.

sent user-message bodies use `user_bg`, which defaults to the midpoint of `bg` and `border`. there is no shading where one of the two is a color of the terminal, unless `user_bg` is given. markdown colors, search matches, selection and the cursor remain visible above it. this shading also applies with inherited terminal background; `appearance.user_highlight: false` disables it.

`variable` colors references to private variables. keybinding hints use `hint_quit` for quit and close, `hint_refresh` for refresh, and `hint_cancel` for cancel, reject and reset. other bindings use `accent`. a palette that leaves them out gets its own `warn` for quit and cancel, `second` for refresh and `accent` for variables. without a theme they are the red, blue, yellow and green of the terminal. the action determines its color, including when its key is rebound.

`appearance.background: inherit` uses the host terminal background for the app. `terminal.background: inherit` does the same for shells and clears the covered app cells. actual wallpaper visibility depends on the host's transparency. font, alpha percentage and blur must be configured in the terminal or compositor.

## share a theme

a repository with the file `colors/dusk.lua` is enough. it may hold several themes, one file each. others install it with a line in their configuration, as they would in neovim:

```lua
require("shroud").setup({
  { "someone/dusk.wraith" },
})
```

or with `/shroud add someone/dusk.wraith`. `/theme dusk` then uses it. [make a theme](https://github.com/erdajt/themes.wraith#make-a-theme) goes through it. a file in `colors` is code of its package, so trust it as you trust the rest of the package. it runs without the api or the libraries of lua, and for a moment only. a package with a `setup` that calls `wraith.theme.register` still works, with `config = true, priority = 1000` in its line.

## welcome and motion

the wings unfurl on an empty conversation. luna beats its wings twice, then holds them open in a glide. the body and wing spots use the theme accent. smaller panes use a compact drawing. a plugin that owns the welcome region supplies its own content.

on the first accepted prompt, the last visible moth pose fades in place before the small mark starts its double wingbeat beside the active phase. replies, cancellation, overlays and text take precedence over the fade. later turns use the small mark directly. kitty and ghostty display it as a three-cell image when the theme gives `fg`, `muted` and `accent` as `#rrggbb`. everywhere else it is drawn with three braille cells. set `WRAITH_IMAGES=0` to select text explicitly.

![luna at startup and while thinking in the wraith workspace](assets/luna.gif)

```text
/set animations false
/set appearance.background inherit
```

disabling animation shows the moth with open wings and a stationary activity mark, without the startup fade. background inheritance applies to the terminal surface, not an independent alpha layer. [the gallery](screenshots.md#themes) shows some palettes in the actual app; [configuration](configuration.md) covers persistence and validation.
