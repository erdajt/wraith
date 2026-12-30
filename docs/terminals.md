# shells

wraith runs a shell in a pty, draws its screen and stages commands in it. which shells there are, where they are shown and which keys act on them belong to an extension: [rift](https://github.com/erdajt/rift.wraith), which ships with wraith and loads through [Shroud](lua/packages.md). without it wraith has no shell keys or commands. another extension can open shells of its own through the same [API](lua/workspace.md#terminals).

`alt+e` toggles the scratch shell, a floating window in the middle of the conversation. `alt+s` toggles the side shell, a split on the right of the conversation. opening a shell puts the keyboard in it; hiding it preserves its process, current directory, environment and running jobs. `ctrl+\` returns the keyboard to the prompt and leaves the shell on screen. `/terminal scratch` and `/terminal side` do what the keys do.

inside a shell, ordinary keys and `ctrl+c` go to its program. wraith keeps its quit key, and rift its toggle and unfocus keys. `shift+pageup` and `shift+pagedown` browse the bounded scrollback. saving an edited suggestion inserts it for review when shell integration is available; it never executes on save.

the side shell is an ordinary split: `ctrl+w` window keys move between it and the conversation and resize it from the conversation's side. both shells are sized as a share of the conversation, not of the whole screen.

## normal mode

press escape twice within the key timeout to read what the shell has printed as text. use vim motions, counts, `/`, `n`/`N`, `v`/`V`, `y`, `Y`, `ye` and `yf<char>` to browse and copy. search highlights matches and moves the cursor to them. `r` reads the text again; `ctrl+g` shares it with the assistant; `i`, `a`, `q` or escape returns to the shell. at the shell's prompt a single escape reaches the shell with the next key, or once the key timeout passes; a program that draws the whole screen gets it at once. a line the terminal wrapped is one line in it. the text is a snapshot of up to the newest 192 KiB, and the program keeps running while you read.

normal mode is an ordinary read-only buffer that rift swaps into the shell's window, so mappings for `buffer.normal` apply to it. the keys, the two shells, their sizes and the restart policy are [rift's options](https://github.com/erdajt/rift.wraith#options).

## appearance

```text
/set terminal.background inherit
/set terminal.foreground inherit
/set terminal.overlay_width 0.7
/set terminal.overlay_height 0.6
/set terminal.split_width 0.4
/set terminal.scrollback 5000
/set shell ["zsh", "-i"]
```

`inherit` emits the terminal's default background or foreground. wraith clears the app content underneath the shell before drawing it. if your host terminal makes its default background transparent, the wallpaper can show through. an opaque host terminal remains opaque.

`theme` uses the active wraith palette. an explicit `#rrggbb` color is also accepted. ansi palette colors from shell applications use the host terminal's palette; explicit truecolor output retains the application's requested colors.

fonts, font size, opacity, blur and wallpaper compositing belong to the host terminal and compositor. a text-mode application cannot select a different font or force real per-window opacity. configure those in ghostty, kitty, wezterm or your terminal's settings. wraith does not pretend that a black background is transparency.

## shell lifecycle

shells start in the launch directory unless `terminal.directory` is configured. a `~/` prefix is expanded. changing the shell or directory applies when a shell starts; `/terminal-restart scratch` or `/terminal-restart side` replaces a running one. typing `exit` starts a replacement shell in the same window after a moment. three exits in quick succession stop the loop if shell startup keeps failing; use `/terminal-restart` after correcting the shell configuration. a hidden shell stays hidden during replacement. the size settings apply the next time a shell is shown.

a shell outlives `/reload`: its program keeps running and printing, and the shell of the same name takes it up again when it is next shown. a shell whose extension is gone after a reload is closed; one whose extension is still loaded but no longer asks for it keeps running unseen until wraith quits or a new shell needs its place. at most eight shells run at once, kept ones included.

exiting wraith closes every pty and terminates its shell process group.

these are linux ptys with a built-in vt screen renderer. cursor movement, alternate screens, scroll regions, bracketed paste, ansi/256/truecolor text, unicode and device reports are supported. scrollback is bounded; resizing preserves cells without paragraph reflow. image protocols, terminal multiplexing protocols and full emulator equivalence are outside the renderer's scope. use the external editor for your complete neovim setup.

## saved-command insertion

a saved command is staged in the shell that has the keyboard. when no shell has it wraith asks for one with the `terminal_wanted` event, which rift answers by showing the shell that had the keyboard last, or the scratch shell; the command is staged in the shell that is shown. with no extension listening, the snippet is saved and its path reported.

`shell: ["zsh"]` and `shell: ["zsh", "-i"]` support automatic insertion. a temporary startup proxy loads your existing `.zshenv`, honors its `ZDOTDIR` changes and leaves subsequent startup files in their normal order. it registers a zsh line-editor widget through `precmd_functions`; a startup configuration that replaces that hook can disable integration. no persistent shell files are edited.

the widget receives a saved command through dedicated pipes and a private temporary file. it inserts only when the line editor is active and both the current buffer and continuation buffer are empty. it assigns text without evaluating it or accepting the line. multiline text is preserved. foreground programs never receive the command through terminal input. the snippet remains on disk under the app's snippets directory.

if input is occupied, the snippet stays staged. `ctrl+c` interrupts shell input; enter retries insertion through the same empty-buffer check. a second save retains its new snippet separately and reports its path instead of overwriting the pending command.

escape requests cancellation while waiting for acknowledgement. after three seconds without acknowledgement, wraith requests cancellation and retains the snippet. cancellation can race with insertion, so a late acknowledgement may report that the text was already inserted. wraith blocks reinsertion while the outcome is unknown. `ctrl+c` can interrupt a foreground program. `/terminal-restart` resets the shell and preserves the snippet for explicit insertion; failed restarts retain its path too.

bash, other shells, wrappers and custom zsh arguments currently use manual staging. enter inserts at the current input position without executing; the next enter executes. clear unfinished input first and insert only at a shell prompt. manual multiline insertion requires bracketed paste. terminal output alone cannot prove that an arbitrary foreground program is ready for a shell command.

a pending command can be reopened with `e`. saving replaces that same staged command. if its shell restarts, the command changes or insertion is still unacknowledged, wraith retains the edit for recovery instead of replacing another shell line.
