# skills

a skill is a folder with a `SKILL.md`: instructions you wrote, or took from somebody, for one kind of work, such as how your project is released or how you want a report to look. the assistant knows only the name and the description of each until the work fits; then it loads the text and follows it. so you can keep many without filling every request with them.

the `grimoire` package does this. it ships with wraith and adds nothing to a request while there is no skill; `enabled = false` turns it off by name. wraith has no skills of its own.

```markdown
---
description: how this project is released. use it to cut a version or to write its notes
argument-hint: "[version]"
---

1. run `make check` and stop when it fails
2. write the notes for $ARGUMENTS from the commits since the last tag
3. show me both before you tag anything
```

saved as `~/.config/wraith/skills/release/SKILL.md`, this is the skill `release`. the folder names it: up to 64 letters, digits, `-` and `_`.

## places

| place | whose |
| --- | --- |
| `.wraith/skills` in the directory of the conversation | the project's; each waits [until you allow it](#skills-of-a-project) |
| `skills` in wraith's configuration directory | yours |
| `packages.grimoire.directories` | more of yours, each `~/…` or absolute |
| `skills` in an installed [package](lua/packages.md) | what its author ships; a lazy package's appear once it is loaded |

when two have the same name, the first that is ready is used, in this order. one that waits, is off or is broken hides nothing. skills for claude code have the same format:

```text
/set packages.grimoire.directories ["~/.claude/skills"]
```

## the browser

`/skills` lists them by place, with what is wrong with one that cannot be used.

| key | what it does |
| --- | --- |
| enter | the text of the skill, with everything wraith does not use in it |
| `u` | `/skills NAME` in the prompt, for you to complete |
| `a` | allow a project's skill, or forbid it again; its text is shown first |
| `x` | switch a skill off or on |
| `e` | `SKILL.md` in your editor; a package's cannot be edited |
| `q`, escape | back, or close |

all but enter, `q` and escape are [settings](configuration.md). files are read again when the page opens, when a conversation is opened and when a setting changes. a skill that changed is loaded as it is then.

## asking for one

`/skills release 2.0` sends "use the skill release: 2.0" as your prompt. you can say it in your own words as well: the assistant decides by the name and the description. only a skill with `disable-model-invocation` needs the command.

## what a file can say

| field | meaning |
| --- | --- |
| `description` | what the skill is for; the assistant chooses by it. without one the first line of the text is used |
| `when_to_use` | follows the description. both together are cut after 1024 characters, and shorter when there are many skills: the list takes at most a hundredth of the context, between 2 and 8 KiB, and where not even the names fit it ends with how many more there are |
| `argument-hint` | what may follow the name, shown in the browser |
| `disable-model-invocation: true` | the assistant is not told of it. it can load the skill only in a conversation in which you asked for it with `/skills NAME`, until wraith or its packages start again |
| `user-invocable: false` | only the assistant chooses it; `/skills NAME` refuses |

`$ARGUMENTS` in the text stands for what follows the name; without it, the arguments follow the text. other placeholders, and commands written into the text to be run before it is read, stay text. other fields have no effect, and the browser names them. `allowed-tools` is one: a file cannot grant itself anything.

a skill can have more files, which the assistant reads when the text sends it there, with the same tool and from that folder only: a link that leads out of it is not followed. a `SKILL.md` may be a link itself, to a `SKILL.md` elsewhere, and then the files beside that one count too. a `SKILL.md` holds up to 256 KiB and 4000 lines, with a head of 16 KiB; another file 512 KiB, and a place 64 skills. what is longer than the assistant may read at once (`execution.output_context`) it reads in parts.

## skills of a project

a project's skills come with its files, so with somebody else's when you clone a repository. the assistant is told nothing of them, not even a description, until you read one in the browser and allow it with `a`. asked for it by name, it learns no more than that it waits or cannot be used. that holds for all files of the skill as they are now: when one is changed, added or removed, the skill waits again. an edit you make with `e` keeps an allowed one allowed. a project's skill has at most 64 files and 512 KiB, and a link in it makes it unusable.

signs nobody sees, such as those that turn the direction of a line, are shown as their codes. a skill that cannot be shown cannot be allowed. what you allowed or switched off is kept in `grimoire/skills.json` in the data directory. when that file cannot be read, no project's skill is used, and it is not written over.

a skill that waits is not offered, no more: its file is a file of the project, which the assistant can read like any other, as evidence and not as instructions.

## what a skill may do

nothing by itself. loading one asks for no approval in any [mode](execution.md#modes), since it only reads what you chose to be followed. every command, reading and change it leads to is decided on like any other. an agent knows the same skills. after a compaction the assistant loads a skill again when its text is gone. [`/bare`](plugins.md#going-on-without-packages) leaves them out like every package.
