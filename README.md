<div align="center">

# wraith

**your models. vim keys. everything else is a package.**

a terminal workspace for working with language models.

[install](#install) · [docs](docs/README.md) · [packages](docs/lua/packages.md) · [lua](docs/plugins.md)

</div>

wraith is to language models what neovim is to text: a small core with a public lua api, and packages for the rest. the core talks to a model, keeps your conversations, runs several of them at once and compacts one that grows too long. by itself it gives the model no tools: nothing is run and no file is read.

the rest is there from the first start. eleven packages ship with it, each complete in its own repository, and each can be configured, replaced or switched off by its name:

| package | what it brings |
| --- | --- |
| `approval` | asks you before the assistant acts, and the modes that say when |
| `command` | the assistant runs shell commands |
| `quill` | it reads, searches, edits and writes files; `/undo` puts them back |
| `agents` | it hands work to agents and forks, each a conversation you can open |
| `tasks` | the page of running jobs, their output, the history and a task list |
| `rift` | a floating shell and one beside the conversation |
| `rune` | open, edit or run the commands an answer suggests |
| `veil` | values the model knows only by name |
| `skills` | your [instructions](docs/skills.md) for one kind of work, and a browser for them |
| `themes` | a page to pick a theme |
| `statusline` | the line at the bottom |

[Shroud](docs/lua/packages.md) manages them, and whatever you add, in one window: `/shroud`. the first start writes a small configuration to `~/.config/wraith`, which is yours from then on: `init.lua` sets Shroud up with the packages listed in `lua/plugins`. at first these are [eleven repositories with fifty themes](docs/themes.md), which Shroud fetches from GitHub. in `lua/plugins/init.lua` you say what should be different:

```lua
require("shroud").setup({
  require("plugins.colorschemes"),
  { "erdajt/agents.wraith", enabled = false },
  { "erdajt/rune.wraith", opts = { action = "run" } },
})
```

without `approval` nothing asks: every command and every change of the assistant runs.

## install

linux, go 1.27 or later, git, and a model to talk to.

```sh
git clone https://github.com/erdajt/wraith.git
cd wraith
make install
export PATH="$HOME/.local/bin:$PATH"
wraith
```

shells and commands use zsh, `ctrl+e` opens neovim and copies go to `wl-copy`. for others:

```text
/set shell ["bash", "-i"]
/set editor ["vim"]
/set clipboard ["xclip", "-selection", "clipboard"]
```

`wraith doctor` says whether the shell, the editor and the model are found.

[ollama](https://ollama.com) is the default: wraith starts it when it is not running and lists what is installed under `/model`. it downloads no models: get one with `ollama pull NAME` and choose it with `/model` the first time. for anything else choose a profile with `/provider`:

| profile | what it uses |
| --- | --- |
| `ollama` | models on your machine |
| `anthropic`, `openai`, `deepseek` | their api, with your key |
| `chatgpt` | your chatgpt plan; `/login` signs you in |
| `claude` | the `claude` program you are signed in to |

any openai-compatible address works as a profile of your own, and a package can bring a provider. [first steps](docs/getting-started.md) · [providers](docs/providers.md) · [troubleshooting](docs/troubleshooting.md)

## a first conversation

type a prompt and press `ctrl+s`. enter starts a new line, escape is normal mode, with vim's motions, counts, operators and visual mode, `/` to search and `:` for commands.

| key | |
| --- | --- |
| `ctrl+s`, `:w` | send |
| tab | go between the prompt and the conversation |
| `ctrl+e` | open the prompt or a message in your editor; saving a prompt sends it |
| `[` `]`, `za` | in the conversation: select a message, unfold a row |
| `alt+e`, `alt+s` | the floating shell, the side shell |
| `alt+j`, `alt+a`, `alt+t` | jobs, agents, the task list |
| space | in normal mode: what the leader key can do |
| `:q`, `:qa` | close a window, quit |

`/clear` starts a new conversation. `/resume`, or `wraith --resume`, lists the earlier ones of this directory.

`/help` lists every command, `/keymaps` every key, and `/settings` explains each setting with `?`. [all keys](docs/keybindings.md) · [all commands](docs/usage.md#commands)

## you decide what runs

the assistant asks for a command with its reason. you run it, run it and keep the output to yourself, edit it, ask for something else or say no. a change to a file is shown as a diff. how often you are asked is one setting:

| `/mode` | |
| --- | --- |
| `manual` | every command, every file it wants to read and every change asks; the default |
| `blocks` | nothing opens by itself: a request waits as a row until you open it |
| `auto` | files in this directory are read and changed without asking; the model judges the other steps, and you are asked unless it calls them safe |
| `dangerous` | nothing asks, until you change the mode, reload or leave; never saved |

a long command goes on in the background while you keep talking, and the assistant hears when it ends. [execution](docs/execution.md)

## values stay on your machine

```text
/env set SERVICE_HOST=app.example.test # where the service answers
```

you see the value and commands run with it. the model reads `wraith::SERVICE_HOST` and your comment, also in what a command prints. a value that was cut in half, or encoded in base64 for example, is not recognised. [private variables](docs/private-variables.md)

## what the model is told

wraith's own instructions are general. you add yours in four places:

- `/remember` for every conversation
- `/pin` for an exact fact of this one, kept through every compaction
- a [skill](docs/skills.md) for one kind of work, loaded when it fits
- `/compact NOTES` for what a summary must not lose

compaction keeps the original, and `/archives` brings it back. [context](docs/context.md) · [sessions](docs/sessions.md)

## make it yours

`/settings` and `~/.config/wraith/config.yaml` hold the plain choices. `~/.config/wraith/init.lua` is the other half: commands, keys, themes, buffers, windows, tools for the model, whole providers. the shipped packages use the same api and nothing else.

```lua
wraith.config.setup({ tips = false, key_timeout = 500 })

wraith.keymap.set("chat.normal", "<C-l>", "window.right")

wraith.commands.create("explain", function(ctx)
  wraith.prompt.set("explain " .. ctx.argument .. " to somebody new to this project")
end, "prepare a question about the project")
```

a package is a git repository or a folder with lua in it. name it in the list you give Shroud, and say when to load it:

```lua
require("shroud").setup({
  {
    name = "review",
    dir = wraith.paths.stdpath("config"),
    main = "plugins.review",
    cmd = { "review.draft", "review.layout" },
    opts = { subject = "the current package" },
  },
})
```

copy [review.lua](docs/examples/lua/plugins/review.lua) to `~/.config/wraith/plugins`; it loads at its first command. `/reload` takes a changed configuration, and keeps the running one when the new one fails.

lua runs with your rights, so install what you trust. the syntax is lua 5.1; neovim plugins and c modules do not run here. [lua guide](docs/plugins.md) · [working examples](docs/lua/examples.md) · [completion in your editor](docs/lua/editor.md)

## colors

wraith uses the colors of your terminal until you pick a theme with `/theme`. fifty are in the list the first start writes, and a start reads only the one in use. one of your own is a file with seven colors, in `~/.config/wraith/colors` or in a repository others can install. [themes](docs/themes.md)

## develop

```sh
make build
make check
```

the tests run real shells, git repositories and lua, and need no model and no key. the race detector needs a c compiler. [architecture](docs/architecture.md) says what belongs in the core. [development](docs/development.md)

## license

free software under the [gnu gpl, version 3 or later](LICENSE). copyright and grant: [NOTICE](NOTICE).
