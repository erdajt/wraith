# shells

wraith runs a shell in a pty, draws its screen and puts a text on its line. which shells there are, where they are shown, which keys act on them, how a command is staged and what the assistant is given of them belong to an extension: [rift](https://github.com/erdajt/rift.wraith), which ships with wraith and loads through [Shroud](lua/packages.md). without it wraith has no shell keys or commands. another extension can open shells of its own through the same [API](lua/workspace.md#terminals).

`alt+e` toggles the scratch shell, a floating window in the middle of the conversation. `alt+s` toggles the side shell, a split on the right of the conversation. opening a shell puts the keyboard in it; hiding it preserves its process, current directory, environment and running jobs. `ctrl+\` returns the keyboard to the prompt and leaves the shell on screen. `/terminal scratch` and `/terminal side` do what the keys do.

inside a shell, ordinary keys and `ctrl+c` go to its program. wraith keeps its quit key, and rift its toggle and unfocus keys. `shift+pageup` and `shift+pagedown` browse the bounded scrollback. saving an edited suggestion puts it on the line for review where the shell can say that its line is empty; it never executes on save.

the side shell is an ordinary split: `ctrl+w` window keys move between it and the conversation and resize it from the conversation's side. the scratch shell is sized as a part of the whole screen, the side shell as a part of the conversation.

## normal mode

press escape twice within the key timeout to read what the shell has printed as text. use vim motions, counts, `/`, `n`/`N`, `v`/`V`, `y`, `Y`, `ye` and `yf<char>` to browse and copy. search highlights matches and moves the cursor to them. `r` reads the text again; `ctrl+g` shares it with the assistant; `i`, `a`, `q` or escape returns to the shell. at the shell's prompt a single escape reaches the shell with the next key, or once the key timeout passes; a program that draws the whole screen gets it at once. a line the terminal wrapped is one line in it. the text is a snapshot of up to the newest 192 KiB, and the program keeps running while you read.

normal mode is an ordinary read-only buffer that rift swaps into the shell's window, so mappings for `buffer.normal` apply to it. the keys, the two shells, their sizes and the restart policy are [rift's options](https://github.com/erdajt/rift.wraith#options).

## appearance

```text
/set terminal.background inherit
/set terminal.foreground inherit
/set terminal.scrollback 5000
/set shell ["zsh", "-i"]
/set packages.rift.scratch_width 0.7
/set packages.rift.scratch_height 0.6
/set packages.rift.side_width 0.4
```

`inherit` emits the terminal's default background or foreground. wraith clears the app content underneath the shell before drawing it. if your host terminal makes its default background transparent, the wallpaper can show through. an opaque host terminal remains opaque.

`theme` uses the active wraith palette. an explicit `#rrggbb` color is also accepted, and so are `default` and `0` to `15` for the terminal's own. ansi palette colors from shell applications use the host terminal's palette; explicit truecolor output retains the application's requested colors.

fonts, font size, opacity, blur and wallpaper compositing belong to the host terminal and compositor. a text-mode application cannot select a different font or force real per-window opacity. configure those in ghostty, kitty, wezterm or your terminal's settings. wraith does not pretend that a black background is transparency.

## shell lifecycle

shells start in the launch directory unless `terminal.directory` is configured. a `~/` prefix is expanded. changing the shell or directory applies when a shell starts; `/terminal-restart scratch` or `/terminal-restart side` replaces a running one. typing `exit` starts a replacement shell in the same window after a moment. three exits in quick succession stop the loop if shell startup keeps failing; use `/terminal-restart` after correcting the shell configuration. a hidden shell stays hidden during replacement. a size or a key of the `rift` package holds as soon as it is set.

a shell outlives `/reload`: its program keeps running and printing, and the shell of the same name takes it up again when it is next shown. a shell whose extension is gone after a reload is closed; one whose extension is still loaded but no longer asks for it keeps running unseen until wraith quits or a new shell needs its place. at most eight shells run at once, kept ones included.

exiting wraith closes every pty and terminates its shell process group.

these are linux ptys with a built-in vt screen renderer. cursor movement, alternate screens, scroll regions, bracketed paste, ansi/256/truecolor text, unicode and device reports are supported. scrollback is bounded; resizing preserves cells without paragraph reflow. image protocols, terminal multiplexing protocols and full emulator equivalence are outside the renderer's scope. use the external editor for your complete neovim setup.

## saved-command insertion

a command you edited waits in the shell shown last, or in the scratch shell: rift shows the shell with the command in a small window over it. a shell that can say that its line is empty gets the command there at once, for you to review, and the window goes. otherwise the window has the keys:

| key | what it does |
| --- | --- |
| enter | puts the command on the shell's line; the next enter runs it |
| `r` | runs it at once as a [tracked command](execution.md#background-jobs-and-history) |
| `e` | opens it in your editor again |
| `ctrl+c` | interrupts what is on the shell's line |
| escape | drops the command |

only one command waits in a shell. a second one is refused, and the notice says where its text was saved. a waiting command outlives a hidden shell, a shell that starts again and `/reload`.

`shell: ["zsh"]` and `shell: ["zsh", "-i"]` can say whether their line is empty. a temporary startup proxy loads your existing `.zshenv`, honors its `ZDOTDIR` changes and leaves subsequent startup files in their normal order. it registers a zsh line-editor widget through `precmd_functions`; a startup configuration that replaces that hook can disable it. no persistent shell files are edited.

the widget receives the command through dedicated pipes and a private temporary file. it inserts only when the line editor is active and both the current buffer and the continuation buffer are empty. it assigns text without evaluating it or accepting the line. multiline text is preserved. foreground programs never receive the command through terminal input.

if the line holds something, the command goes on waiting: clear the line and press enter again. escape takes back a command the shell has not answered for yet, and after three seconds without an answer wraith takes it back itself. the shell may have inserted it just before; the notice says what became of it. until the shell answers it takes no other text, and `/terminal-restart` ends the wait.

bash, other shells, wrappers and custom zsh arguments cannot tell whether their line is empty, so the command always waits for enter there. clear unfinished input first, and insert only at a shell prompt: terminal output alone cannot prove that a program is ready for a shell command. a command of several lines needs a shell with bracketed paste.
