# skills

a skill is a folder with a `SKILL.md`: instructions you wrote, or took from somebody, for one kind of work, such as how your project is released or how you want a report to look. the assistant knows only the name and the description of each until the work fits; then it loads the text and follows it. so you can keep many without filling every request with them.

the `skills` package does this. it ships with wraith and adds nothing to a request while there is no skill; `enabled = false` turns it off by name. wraith has no skills of its own.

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
| `packages.skills.directories` | more of yours, each `~/…` or absolute |
| `skills` in an installed [package](lua/packages.md) | what its author ships; a lazy package's appear once it is loaded |

when two have the same name, the first that is ready is used, in this order; a [state](#states) holds for the name. one that waits, is off or is broken hides nothing. skills for claude code have the same format:

```text
/set packages.skills.directories ["~/.claude/skills"]
```

## the browser

`/skills` lists them by place: `●` is used, `◆` waits for you, `○` is off or stands behind another of its name, `×` cannot be used and says why. the first line says how much all of them take of each request.

| key | what it does |
| --- | --- |
| enter | the text of the skill, what it costs, and everything wraith does not use in it. there, on the name of another file of a project's skill, the text of that file |
| `u` | `/skills NAME` in the prompt, for you to complete |
| `a` | allow a project's skill, or forbid it again; its text is shown first |
| `x` | switch a skill off, or back to the state it had |
| `s` | choose its [state](#states) |
| `S` | choose a state for this project only |
| `i` | make a new skill: its name, for whom it is, and a template in your editor. closed without saving, or with nothing changed in it, nothing is made |
| `e` | `SKILL.md` in your editor; a package's cannot be edited |
| `m` | rename it, or copy it with its files to yours or to this project |
| `d` | delete it, after one question. wraith keeps no copy |
| space | select it; an action is then done with all that are selected |
| `V` and motions | mark several, for space or for an action |
| `f` | show only those with every word you give in their name or description. what it hides is no longer selected |
| `o` | another order: by place, by use, by length |
| `r` | read all files again |
| `?` | all keys |
| `q`, escape | back, or close; escape first drops what is selected |

with several selected, `a` shows the texts of those that wait one after the other, and `a` allows each and goes on. skills of packages and of `packages.skills.directories` are read, used and given a state, not renamed or deleted. when something cannot be done with one of several, it is done with the others, and you are told which was left and why. the title says how many are selected. all keys that are letters are [settings](configuration.md). what changed on disk is read when the page opens, and before each of your prompts is sent.

## states

| state | the assistant |
| --- | --- |
| `on` | is told the name and the description, and loads the text when it fits |
| `name` | is told the name only |
| `asked` | is told nothing, and loads the text when you ask for the skill |
| `always` | has the whole text in every request |
| `off` | never gets it |

a project's skill that waits can only be switched off and on. off, it is not announced any more; on, it waits again.

a state belongs to a name. the one that holds everywhere is kept in `skills/skills.json` beside your configuration, and moves with it:

```json
{ "version": 1, "states": { "style": "always", "xlsx": "off" } }
```

a project can have a state of its own, which goes before that one; it is kept in the data directory, and nothing in the files of a project sets one. a file can only narrow what you choose: one with `disable-model-invocation` is never told, whatever its state.

while a file with your decisions cannot be read, or was written by a newer wraith, every skill acts as `asked` at most: what you switched off or held back may stand in it. you are told once, and nothing is written over it; moved away, you start anew.

`always` costs its text in each request, which its row shows. one text has up to 16 KiB and all of them 32 KiB, as far as other packages leave room; a skill that finds none is told like one that is `on`, and its row says so.

## asking for one

`/skills release 2.0` sends "use the skill release: 2.0" as your prompt. you can say it in your own words as well: the assistant decides by the name and the description. only a skill with `disable-model-invocation` needs the command.

## what a file can say

| field | meaning |
| --- | --- |
| `description` | what the skill is for; the assistant chooses by it. without one the first line of the text is used |
| `when_to_use` | follows the description. both together are cut after 1536 characters, and shorter when there are many skills: the list takes at most a hundredth of the context, between 2 and 15 KiB, and where not even the names fit it ends with how many more there are |
| `argument-hint` | what may follow the name, shown in the browser |
| `disable-model-invocation: true` | the assistant is not told of it. it can load the skill only in a conversation in which you asked for it with `/skills NAME`, until wraith or its packages start again |
| `user-invocable: false` | only the assistant chooses it; `/skills NAME` refuses |

`$ARGUMENTS` in the text stands for what follows the name; without it, the arguments follow the text. other placeholders, and commands written into the text to be run before it is read, stay text. other fields have no effect, and the browser names them. `allowed-tools` is one: a file cannot grant itself anything.

a skill can have more files, which the assistant reads when the text sends it there, with the same tool and from that folder only: a link that leads out of it is not followed. a `SKILL.md` may be a link itself, to a `SKILL.md` elsewhere, and then the files beside that one count too. a `SKILL.md` holds up to 256 KiB and 4000 lines, with a head of 16 KiB; another file 512 KiB. a place has up to 256 skills, a project 64. what is longer than the assistant may read at once (`execution.output_context`) it reads in parts.

## skills of a project

a project's skills come with its files, so with somebody else's when you clone a repository. the assistant is told nothing of them, not even a description, until you read one in the browser and allow it with `a`. asked for it by name, it learns no more than that it waits or cannot be used. that holds for all files of the skill as they are now: when one is changed, added or removed, the skill waits again. a project's skill has at most 200 files and 4 MiB, and a link in it makes it unusable.

signs nobody sees, such as those that turn the direction of a line, are shown as their codes. a skill that cannot be shown cannot be allowed. the files it is allowed together with are named under its text, and enter shows one; of a file that is no text, or has more than 400000 bytes, you see only the size. what you write or copy in the browser is allowed, and so is an edit of a skill that was allowed as it stood. an edit of one that waits leaves it waiting. what you allowed is kept in `skills/skills.json` in the data directory. while that file cannot be read, no project's skill is used.

a skill that waits is not offered, no more: its file is a file of the project, which the assistant can read like any other, as evidence and not as instructions.

## what a skill may do

nothing by itself. loading one asks for no approval in any [mode](execution.md#modes), since it only reads what you chose to be followed. every command, reading and change it leads to is decided on like any other. an agent knows the same skills. after a compaction the assistant loads a skill again when its text is gone. [`/bare`](plugins.md#going-on-without-packages) leaves them out like every package.
