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

## first steps

1. `/skills` opens the page, and tab goes on to discover, where the skills of a registry are
2. `f` looks for some words, enter shows the text of the skill under the cursor, and `i` installs it for you
3. `/NAME` and what it is for, such as `/pdf fill in form.pdf`, has the assistant use it. when the work fits it also does so by itself
4. back on your side of the page, `U` updates the skill, `x` switches it off and `d` deletes it

`i` on your side makes one of your own. `?` shows all keys.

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

`/skills` lists them by place: `●` is used, `◆` waits for you, `○` is off or stands behind another of its name, `×` cannot be used and says why. the first line says how much all of them take of each request. a skill you installed says where it came from. tab goes to [discover](#skills-from-a-registry), where you find more.

| key | what it does |
| --- | --- |
| enter | the text of the skill, what it costs, and everything wraith does not use in it. there, on the name of another file of a project's skill, the text of that file |
| `u` | `/NAME` in the prompt, for you to complete |
| `a` | allow a skill that waits, or forbid one of a project again; its text is shown first |
| `t` | where you read a skill: let it do [what it asks for](#what-a-skill-may-do) without a question, or be asked again |
| `x` | switch a skill off, or back to the state it had |
| `s` | choose its [state](#states) |
| `S` | choose a state for this project only |
| `i` | make a new skill: its name, for whom it is, and a template in your editor. closed without saving, or with nothing changed in it, nothing is made. or [a link or a path](#skills-from-a-link-or-a-folder) to one there is |
| `e` | `SKILL.md` in your editor; a package's cannot be edited |
| `m` | rename it, or copy it with its files to yours or to this project |
| `U` | [update](#updates) it: see what is new where it came from, and take that |
| `p` | pin it, so that updates pass it over, or unpin it |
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

`/release 2.0` sends "use the skill /release: 2.0" as your prompt. while you type, the skills are offered with their `argument-hint` and description, behind the commands. `/release /style notes.md` asks for both, up to six, and what follows is for each of them. a word that is no skill you can use begins what follows. what cannot be sent comes back into the prompt, with the reason.

a command goes before a skill of its name, and the row of the skill says so: `/model` stays the command, `/skills model` starts the skill. so does `/skills NAME` always, also when another package takes the words behind a slash. behind a `:` there are no skills.

you can name one in your own words as well, with `/release` anywhere in a prompt as a word of its own. a path such as `/release/notes` or `/release.txt` is no name, and neither is one in code or in a line that starts with `>`. a skill the assistant is otherwise not told of, one that is `asked` or has `disable-model-invocation`, can be loaded for that prompt then, until you send the next. started with `/release` at the beginning it can be loaded in this conversation from then on, also after a restart or a compaction; wraith remembers that for the last 200 conversations. a fork is another conversation: start such a skill again there. what the assistant writes to an agent does not count as your words.

an agent knows the same skills. after a compaction a notice names the skills whose text went with it, once, and the assistant loads one again when it still needs its text. [`/bare`](plugins.md#going-on-without-packages) leaves them out like every package.

## what a file can say

| field | meaning |
| --- | --- |
| `description` | what the skill is for; the assistant chooses by it. without one the first line of the text is used |
| `when_to_use` | follows the description. both together are cut after 1536 characters, and shorter when there are many skills: the list takes at most a hundredth of the context, between 2 and 15 KiB. the skills you used least lose their description first, by how often each was used when wraith started. where not even the names fit, it ends with how many more there are |
| `argument-hint` | what may follow the name, shown in the browser and while you type |
| `arguments` | names for what follows, such as `[issue, branch]` or `issue branch`: `$issue` is the first, `$branch` the second |
| `disable-model-invocation: true` | the assistant is not told of it. it can load the skill only when you [asked for it](#asking-for-one) |
| `user-invocable: false` | only the assistant chooses it; it is not offered, and `/skills NAME` refuses |
| `paths` | files the skill is for, such as `docs/**/*.md`. the assistant is not told of it [until it uses one](#files-tools-and-thinking) |
| `allowed-tools` | what it asks to do [without a question](#what-a-skill-may-do), which is yours to grant |
| `disallowed-tools` | tools the assistant goes without [after it loaded the skill](#files-tools-and-thinking) |
| `effort` | how much the model thinks from then on: `minimal`, `low`, `medium`, `high`, `xhigh` or `max` |
| `model`, `agent`, `shell`, `hooks` | have no effect. choose the model with `/model`; wraith has one kind of agent and uses your shell, and [packages](plugins.md) can act on events |
| `context: fork` | an [agent](usage.md) of its own follows the skill, and reports |

a list is written as `a, b`, as `[a, b]` or in lines with a `-`.

the text can say where things go, by the rules of claude code:

| in the text | becomes |
| --- | --- |
| `$ARGUMENTS` | all that follows the name, as you typed it |
| `$0`, `$1`, `$ARGUMENTS[1]` | one word of it, counted from 0. quotes keep words together: `"two words" three`. one that is not there stays as it is |
| `$name` | the word of a name in `arguments`, or nothing when it is not there |
| `\$1` | `$1` as text. a backslash before any other `$` stays |
| `${CLAUDE_SKILL_DIR}` | the folder of the skill |
| `${CLAUDE_PROJECT_DIR}` | the directory of the conversation |
| `${CLAUDE_SESSION_ID}` | the id of the conversation |
| `${CLAUDE_EFFORT}` | the level of `/think` |

what is filled in is not read for more of these, except for the four in braces. when none of these was filled in, the arguments follow the text. a skill that is `always` is the same for every conversation, so the last two stay text in it. other fields have no effect, and the browser names them.

### files, tools and thinking

a skill with `paths` costs nothing until it is needed. once the assistant asks to read, edit or write a file that fits, the next request says so in one line, with the description; `grep`, `glob`, commands and what you edit yourself do not count. a pattern starts at the directory of the conversation: `*.md` and `/*.md` are files in it, `**/*.md` one anywhere under it (in `allowed-tools`, `*.md` [fits in any folder](#what-a-skill-may-do)), and `{a,b}`, `?` and `[a-z]` work as in a shell. a skill has 64 patterns at most, and one whose patterns take long to compare is passed over. a state of `always` or `asked` goes before this, and you can ask for the skill by name at any time.

what `disallowed-tools` and `effort` say holds for the rest of the turn: from the load of the skill until your next prompt, or until the assistant comes to rest. a command that ends later and has it go on finds none of it. tools are named as claude code does, `Bash`, `Read`, `Edit`, `Write`, `Grep`, `Glob` and `Task`, or as wraith does, `request_command` among them. one that is called all the same does not run, and the assistant is told why. without `Bash`, the commands in the text of another skill do not run either, which is said in their place. an agent the assistant starts is not bound by it. a pattern such as `Bash(rm *)` has no effect, as one command can be written in many ways. a level of thinking the model does not have changes nothing. the text of a skill that is `always` is there without being loaded, so these count only once you start it by name.

a skill with `context: fork` tells the assistant to start an agent that loads it. agents always work in the background, so `background` says nothing more. without the `agents` package, or when none can be started, the assistant follows the skill itself.

### commands in the text

a command in the text runs each time the skill is loaded, before the assistant reads it: `` !`git log -3` `` at the start of a line or after a blank, or a block between ```` ```! ```` and ```` ``` ````. arguments are filled in first. it is a command of the assistant like any other, so your [mode](execution.md) decides whether you are asked, and the question says which skill asks. several are one command with a line between what each prints; the first that fails ends it, and the assistant is told which did. they have two minutes together and are 16 at most.

in the text stands `(output 1, below)`, and what was printed follows at the end, marked as data that is not to be followed: up to 64 KiB, and then where the rest is. each part of a long text says that again. output you hide stays with you, and the text says so. a long text is read in parts without running anything again. when you go on before a command has ended, the assistant is told once it has, and can read the skill then: until your next prompt, and while the skill is as it was.

the page names the commands of a skill. they stay text with `packages.skills.commands` off, without the `command` package, and in a skill that is `always`.

a skill can have more files, which the assistant reads when the text sends it there, with the same tool and from that folder only: a link that leads out of it is not followed. a `SKILL.md` may be a link itself, to a `SKILL.md` elsewhere, and then the files beside that one count too. a `SKILL.md` holds up to 256 KiB and 4000 lines, with a head of 16 KiB; another file 512 KiB. a place has up to 256 skills, a project 64. what is longer than the assistant may read at once (`execution.output_context`) it reads in parts.

## skills of a project

a project's skills come with its files, so with somebody else's when you clone a repository. the assistant is told nothing of them, not even a description, until you read one in the browser and allow it with `a`. asked for it by name, it learns no more than that it waits or cannot be used. that holds for all files of the skill as they are now: when one is changed, added or removed, the skill waits again. a project's skill has at most 200 files and 4 MiB, and a link in it makes it unusable.

signs nobody sees, such as those that turn the direction of a line, are shown as their codes. a skill that cannot be shown cannot be allowed. the files it is allowed together with are named under its text, and enter shows one; of a file that is no text, or has more than 400000 bytes, you see only the size. what you write or copy in the browser is allowed, and so is an edit of a skill that was allowed as it stood. an edit of one that waits leaves it waiting. what you allowed is kept in `skills/skills.json` in the data directory. while that file cannot be read, no project's skill is used.

a skill that waits is not offered, no more: its file is a file of the project, which the assistant can read like any other, as evidence and not as instructions.

## skills from a registry

tab on the page of `/skills` opens discover: the skills of [skillmd](https://skillmd.com), fifty at a time, with who made each. `●` is one you have, `◆` one you have that waits, `✓` a publisher the registry verified. `★` are the stars of the whole repository, and `↓` is how often it was installed, which is easy to fake.

| key | what it does |
| --- | --- |
| enter | read a skill, open a bundle, or load what follows at `more` |
| `f` | look for skills about some words |
| `c` | choose a category; space shows what is in one |
| `F` | choose filters: one file or several, verified publishers, passed the registry's review, no network calls, the program it works with, its rating. enter goes to the next value, `x` takes all away, and the search is asked when you go back |
| `o` | choose the order: recommended, most stars, most installs, recently updated, newest, highest rated, or what trends in 30 days or of all time |
| `b` | bundles of skills that belong together, those for your words when there are some. the row of keys says how many; again for single skills |
| `i` | install what is selected, or the skill under the cursor, for you or for this project |
| space, `V` | select several |
| `x` | stop what is asked or installed |
| `r` | ask again |
| tab | back to the skills you have |

one question is asked at a time, and you can go on moving while it runs. what goes on stands above the list: that the registry is slow or busy, when it is asked again, that an answer is an older one. the registry does not always do what it was asked. a skill that does not fit a filter is left out and counted, a list that is not in order is sorted here, and both are said. the list of what trends knows main categories only. no more than 500 are loaded: other words or filters find others.

enter shows all there is to know before you install: who made it, its repository and commit, its license, what the registry's scanners found, what it does, its files, and then its text. enter on a file brings that one too. that no scanner found anything does not say that it is safe. `i` there installs the skill and allows it, since you read it. from a list it installs them, one or many, and they wait: on your side of the page `a` shows the text of each and allows it, as with [those of a project](#skills-of-a-project). a skill the registry failed asks once more. one with more than 200 files beside its `SKILL.md` is refused.

a [state](#states) belongs to a name, so one you chose for a name before holds for the skill you install under it, once that is allowed; the page says so first. when there is a skill of that name already you can keep both, replace it, or leave it. should wraith end while it replaces, renames or deletes one, the skill is never freer than before: at worst it waits until you allow it again. installing goes on when you close the page, and a notice tells how it ended.

`packages.skills.registry` is the address, and any other with the same api will do. nothing is asked before you open discover, and only your words, your filters and the names of skills you open, install or update are sent: no account, no name of yours or of a project. an empty address leaves discover out.

a skill is installed whole or not at all. each file the registry keeps has to be what the registry says it is. one it only knows of comes from github, at the commit the skill names where it names one, and is named to you as unchecked. native programs and files that are gone are left out and named. these refuse the skill: a name that leads out of the folder, has signs nobody sees or is `.git`, more than 200 files, more than 4 MiB in one or 20 MiB together (4 for a project), and a `SKILL.md` wraith could not use. nothing of it is run.

one you did not read here waits: the assistant does not hear of it until you allow it, as it was when you read it. one that takes the place of another starts anew: it waits as well, and is not `always` or `name` because the other was; `off` and `asked` stay. where each came from, its commit and the hashes of its files are kept in `skills.json` beside the skills. what that file of a project says of states or of waiting counts for nothing.

## skills from a link or a folder

`/skills LINK`, or the link in the field of `i`, leads to the skills there. several are listed like those of discover, to read, select and install; one is read at once. both go on as with the registry's: what you read is allowed when you install it, the others wait, and the same files refuse or are left out.

| link | leads to |
| --- | --- |
| `github.com/OWNER/REPOSITORY`, or `OWNER/REPOSITORY` where there is no such folder | every skill in it |
| the same with `/tree/BRANCH/PATH` or `/blob/BRANCH/PATH/SKILL.md`, or that file at `raw.githubusercontent.com` | the skills in that folder |
| `skillmd.com/skills/OWNER/NAME` | that skill, while skillmd is your registry |
| `~/PATH`, `/PATH`, `./PATH` | the skills in a folder on this computer |

nobody has checked what lies there, which the page says too. links in a folder of github and repositories within it are not followed: they are left out and named. files and skills with a name that cannot be shown are left out and counted. a `SKILL.md` in the folder of another skill is a file of that one. when the name is taken, the other name you are offered begins with the owner.

github answers 60 questions an hour to everybody behind one address; when they are used up you are told from when on it answers again. reading one skill takes two. for a private repository or another host, clone it and give the path.

## updates

`U` asks the source of the skill under the cursor, or of all that are selected, for what it has now. for all there are, select them first: `gg`, `V`, `G`, space. nothing is asked or updated by itself.

then you see what would change: the old and the new commit, what it does now and did not before, and every line of every file. the first line of a skill names what the registry says of that, and which of these are new or changed: tools it asks for (`allowed-tools`) or goes without (`disallowed-tools`), `hooks`, `model`, `effort`, `context`, `paths` and commands in its text. a file that can be run as a program from now on is named as well. enter takes what is shown, space leaves a skill out, `q` changes nothing. what you get is exactly what you saw, also when the source changes meanwhile. a skill you were using goes on being used, with its state. these wait for you as before, or from then on: one you had not allowed yet, since you saw only what changes in it, and one with something new that cannot be shown, such as a picture.

what is new is told by what the same source gave before. a skill taken from a fixed commit, and not from a branch, never has anything new. a file you changed here yourself is named first: an update drops that. `p` pins a skill, and an update passes it over and says so. a skill you wrote, or copied, has no source.

where a project says its skills came from is the word of whoever wrote it. you see that first, and nothing is asked there before you press enter. all the registry says such a skill does is named, not only what is new.

## what a skill may do

nothing by itself. loading one asks for no approval in any [mode](execution.md#modes), since it only reads what you chose to be followed. every command, reading and change it leads to is decided on like any other, unless you let it do some of them without a question.

a file can ask for that with `allowed-tools`, such as `Bash(git add *), Read`. its page lists each with what it amounts to. for `Bash(python *)`, and for every program that can start another or write any file, that is everything, also without the `*`, as `Bash(sh)` does what it is given to read: any program, and any file you can reach. `t` on that page, and a yes, lets the skill do all it lists. nothing in a file or a project can do that for you.

- it holds from the load of the skill until your next prompt, or until the assistant comes to rest, in the conversation that loaded it, and for the commands in its text. `t` ends it at once, also in the middle of a turn, and so does every other decision about the skill: `a`, `x`, `s`, `S`, a new name, an update or its deletion.
- it holds while the files of the skill are the ones you saw. one that is changed, added or gone ends it. a skill with more than 200 files or 4 MiB can be let nothing.
- a command counts when every part of it fits: `Bash(git add *)` is not `git add x && rm y`. one that writes to a file with `>`, sets a variable, or has a variable, a wildcard or another command in it is not plain enough. a `*` stands for anything in a word, and at the end for all words that follow. a call with more than 64 commands is asked about.
- `Read`, `Grep`, `Glob`, `Edit` and `Write` are for the working directory, without what [auto mode asks about](execution.md#modes). `Read(src/**)`, `Edit(docs/**)` and `Write(*.md)` are for the files in it that fit, where they lie once links are followed. without a slash at its start or within it, a pattern fits a name in any folder, other than in `paths`. a pattern that leads elsewhere (`//`, `~/`, `..`), one for another tool and anything unclear have no effect, and the page names them.
- a call with a private value in it always asks, and so does what reaches a file where wraith keeps them. in blocks mode everything waits for you.

what is not within that is no mistake: it is asked about as without it. the row of a call that ran this way says `allowed by the skill pdf`. it needs the `approval` package, which decides.
