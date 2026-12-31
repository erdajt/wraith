# themes

`/theme` lists built-in and custom palettes. `theme` in config.yaml sets the default. the cursor, selection, search matches, thinking, menus and animated welcome icon use the selected palette.

built-ins: **phosphor**, **tokyo**, **ember**, **ice**, **mono**, **rose-pine**, **dracula**, **everforest**, **nord**, and **catppuccin-mocha**.

custom palettes require seven quoted colors: `#rrggbb`, `default` or `0` to `15`, the last two for the colors of the terminal itself. optional user-message and hint colors are shown below:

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

`bg` and `fg` set the main surface and text. `muted` colors secondary text and expanded thinking. `accent` drives the cursor and primary actions; `second` colors visual selections. `warn` is used for search matches and warnings. a custom name appears in the picker; reusing a built-in name overrides its palette.

sent user-message bodies use `user_bg`, which defaults to the midpoint of `bg` and `border`. there is no shading where one of the two is a color of the terminal, unless `user_bg` is given. markdown colors, search matches, selection and the cursor remain visible above it. this shading also applies with inherited terminal background; `appearance.user_highlight: false` disables it.

`variable` colors references to private variables. keybinding hints use `hint_quit` for quit and close, `hint_refresh` for refresh, and `hint_cancel` for cancel, reject and reset. other bindings use `accent`. a palette that leaves them out gets its own `warn` for quit and cancel, `second` for refresh and `accent` for variables. the action determines its color, including when its key is rebound.

`appearance.background: inherit` uses the host terminal background for the app. `terminal.background: inherit` does the same for shells and clears the covered app cells. actual wallpaper visibility depends on the host's transparency. font, alpha percentage and blur must be configured in the terminal or compositor.

upstream palette references: [rose pine](https://rosepinetheme.com/palette/), [dracula](https://github.com/dracula/dracula-theme), [everforest](https://github.com/sainnhe/everforest/blob/master/palette.md), [nord](https://github.com/nordtheme/nord), and [catppuccin](https://github.com/catppuccin/palette).

## welcome and motion

the wings unfurl on an empty conversation. luna beats its wings twice, then holds them open in a glide. the body and wing spots use the theme accent. smaller panes use a compact drawing. a plugin that owns the welcome region supplies its own content.

on the first accepted prompt, the last visible moth pose fades in place before the small mark starts its double wingbeat beside the active phase. replies, cancellation, overlays and text take precedence over the fade. later turns use the small mark directly. kitty and ghostty display it as a three-cell image. other terminals draw it with three braille cells. set `WRAITH_IMAGES=0` to select text explicitly.

![luna at startup and while thinking in the wraith workspace](assets/luna.gif)

```text
/set animations false
/set appearance.background inherit
```

disabling animation shows the moth with open wings and a stationary activity mark, without the startup fade. background inheritance applies to the terminal surface, not an independent alpha layer. [the gallery](screenshots.md#themes) shows every built-in palette in the actual app; [configuration](configuration.md) covers persistence and validation.
