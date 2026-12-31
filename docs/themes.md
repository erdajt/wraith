# themes

wraith has no theme of its own. it draws in the colors of your terminal: the usual text on the usual background, and its cyan, magenta, yellow, green, blue and red for what stands out. secondary text is the usual text drawn faint, so it reads on a dark and on a light background. borders are color 8, which some schemes, such as solarized dark, make the background: they are not seen there without a theme.

a theme is a palette with a name. it comes from a package, which registers one or several, or from `themes` in `config.yaml`. choose one in `/settings.appearance`, which lists those there are, or by its name:

```text
/set theme dusk
/set theme ""
```

the second goes back to none, as `/set theme none` does. `wraith --theme dusk` draws one start in another theme. the cursor, selection, search matches, thinking, menus and the welcome icon use the palette. the package `themes` adds the command `/theme`, a page to look at themes and to install more. [a package can bring its own](plugins.md#settings-and-themes).

the themes `/theme` can install:

| repository | themes |
| --- | --- |
| [rose-pine.wraith](https://github.com/erdajt/rose-pine.wraith) | `rose-pine`, `rose-pine-moon`, `rose-pine-dawn` |
| [tokyonight.wraith](https://github.com/erdajt/tokyonight.wraith) | `tokyonight-night`, `tokyonight-storm`, `tokyonight-moon`, `tokyonight-day` |
| [catppuccin.wraith](https://github.com/erdajt/catppuccin.wraith) | `catppuccin-mocha`, `catppuccin-macchiato`, `catppuccin-frappe`, `catppuccin-latte` |
| [dracula.wraith](https://github.com/erdajt/dracula.wraith) | `dracula`, `dracula-soft` |
| [nord.wraith](https://github.com/erdajt/nord.wraith) | `nord` |
| [nightfox.wraith](https://github.com/erdajt/nightfox.wraith) | `nightfox`, `nordfox`, `carbonfox`, `duskfox`, `terafox`, `dayfox`, `dawnfox` |
| [github.wraith](https://github.com/erdajt/github.wraith) | `github_dark`, `github_dark_default`, `github_dark_dimmed`, `github_light` |
| [eldritch.wraith](https://github.com/erdajt/eldritch.wraith) | `eldritch` |
| [zenbones.wraith](https://github.com/erdajt/zenbones.wraith) | `zenbones`, `forestbones`, `neobones`, `tokyobones`, `rosebones`, `seoulbones`, each also as `…-light`, `duckbones`, `kanagawabones` |
| [everforest.wraith](https://github.com/erdajt/everforest.wraith) | `everforest`, `everforest-soft`, `everforest-hard`, and each as `everforest-light…` |
| [luna.wraith](https://github.com/erdajt/luna.wraith) | `phosphor`, `ember`, `ice`, `mono` |

nothing is downloaded before you choose one there. their colors are those of the neovim plugins of the same names.

a theme that is not there is no error. the colors shown last stay while packages load. when none of them brought it, wraith says so once and draws in the terminal's colors until one does.

before version 6 of `config.yaml` ten palettes were built in, and every file named one of them, `phosphor`. that name in an older file counts as no choice and becomes none. another name stays, and needs the package that has the theme.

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

`bg` and `fg` set the main surface and text. `muted` colors secondary text and expanded thinking. `accent` drives the cursor and primary actions; `second` colors visual selections. `warn` is used for search matches and warnings. a palette here stays as you wrote it, also when a package registers a theme of the same name.

sent user-message bodies use `user_bg`, which defaults to the midpoint of `bg` and `border`. there is no shading where one of the two is a color of the terminal, unless `user_bg` is given. markdown colors, search matches, selection and the cursor remain visible above it. this shading also applies with inherited terminal background; `appearance.user_highlight: false` disables it.

`variable` colors references to private variables. keybinding hints use `hint_quit` for quit and close, `hint_refresh` for refresh, and `hint_cancel` for cancel, reject and reset. other bindings use `accent`. a palette that leaves them out gets its own `warn` for quit and cancel, `second` for refresh and `accent` for variables. without a theme they are the red, blue, yellow and green of the terminal. the action determines its color, including when its key is rebound.

`appearance.background: inherit` uses the host terminal background for the app. `terminal.background: inherit` does the same for shells and clears the covered app cells. actual wallpaper visibility depends on the host's transparency. font, alpha percentage and blur must be configured in the terminal or compositor.

## welcome and motion

the wings unfurl on an empty conversation. luna beats its wings twice, then holds them open in a glide. the body and wing spots use the theme accent. smaller panes use a compact drawing. a plugin that owns the welcome region supplies its own content.

on the first accepted prompt, the last visible moth pose fades in place before the small mark starts its double wingbeat beside the active phase. replies, cancellation, overlays and text take precedence over the fade. later turns use the small mark directly. kitty and ghostty display it as a three-cell image when the theme gives `fg`, `muted` and `accent` as `#rrggbb`. everywhere else it is drawn with three braille cells. set `WRAITH_IMAGES=0` to select text explicitly.

![luna at startup and while thinking in the wraith workspace](assets/luna.gif)

```text
/set animations false
/set appearance.background inherit
```

disabling animation shows the moth with open wings and a stationary activity mark, without the startup fade. background inheritance applies to the terminal surface, not an independent alpha layer. [the gallery](screenshots.md#themes) shows some palettes in the actual app; [configuration](configuration.md) covers persistence and validation.
