# commands and evidence

wraith runs what the assistant asks for as a call of a tool. a command, a read, a change to a file and an agent are all calls, and nothing runs merely because it appeared in a response.

who decides about a call is up to packages. two that ship with wraith matter most here: `approval` asks you, or decides in your place, and `command` gives the assistant the tool that runs commands. each has all of its settings and behaviour in its own readme; this page describes how they work together and what wraith itself does. without any package that decides, every call runs unasked. that is why the shipped manifest marks `approval` as required: nothing is sent to a model while it is missing or broken, until you [turn it off by name](plugins.md#packages-wraith-ships).

## modes

the mode says how the `approval` package treats what the assistant asks for. it stands at the right end of the header, `/mode` reports it and `/mode NAME` changes it, at once and also for a request that already waits.

- **blocks**: the assistant suggests commands in ordinary blocks and may ask for a command, a file or a change to one. nothing it asks for opens a dialog: the request waits as the last row of the conversation, such as `edit scan.go · +3 −1 · waits for you`, until you open it. `enter` on a file-change row opens its proposed text in your configured editor; a click or `/pending` opens its permission menu. `enter` on other waiting rows opens the same question manual mode asks. a window that takes the focus while it shows the end of the conversation starts on that row. one request waits at a time. sending a prompt first sets it aside, and the assistant is told that a read or a change was not decided. tools that never ask, such as the task list or starting an agent, run as they do in manual mode. the assistant sees a command's output only when you share it or `packages.approval.share` is on.
- **manual**, the default: the assistant works through a task. every command and every tool call that asks opens its approval, and each result returns to the assistant. agents start without a dialog, and each command an agent asks for still opens one.
- **auto**: as manual, with a check in front of the dialog. each command and each tool call that would ask is first shown to a separate model call. what the check calls safe runs without asking; everything else opens the ordinary approval with the check's reason on it.
- **dangerous**: as manual, with no dialog. the assistant's commands and tool calls, and those of its agents, run as asked. `/mode dangerous` turns it on. it lasts until wraith quits, reloads its configuration or you choose another mode, and it is never read from or written to configuration, so a workspace never starts in it.

`/mode blocks`, `/mode manual` and `/mode auto` save the mode as `packages.approval.mode`. what an older configuration says under `execution.mode`, also under the name `agent`, moves there when it is loaded.

### what the assistant is given unasked

`packages.approval.share` decides whether the assistant is given, without a step of yours, what you did not approve a step to give it: a file it asks a tool to read, and the output of a command run in blocks mode.

- `mode`, the default, follows the mode: auto mode shares, manual and blocks mode ask.
- `on` and `off` are your own word and hold in every mode, also after `/mode` changes it. with `off`, auto mode asks before a read too.

a command you approve outside blocks mode returns its output in every case, unless you pick hide output on its approval. what stands in your shells is yours: no mode sends it. it reaches the assistant when you share it with `ctrl+g`, or with each request once you set `packages.rift.share` to `true` yourself. dangerous mode asks about nothing.

dangerous mode removes your dialog and nothing else. a [gate](lua/extensions.md#gates) of another package still sees each call and can refuse it or change it. the limit of calls still ends a long turn. commands you run yourself are unaffected.

### the check in auto mode

the check is one request to the conversation's own model, with a context of its own. it is shown three things: the messages you typed, the working directory, and the action (the command and whether it runs in the background, or the tool's name and arguments). it is not shown the assistant's replies, the reason the assistant gave for the request, command output or tool results, so nothing the assistant read or wrote can argue for its own request. private values are replaced by their references before anything is sent. in an agent's conversation the messages are the ones you typed in the conversation that started the agent.

the check answers `safe`, `unsafe` or `unsure` with one sentence. it is told that the work may be offensive security work and that how aggressive an action is does not decide the answer. what decides it is whether the action stays with the targets and files you named, whether it would damage or expose your own machine beyond the task, and whether it can tell what the action does at all.

- a command that plainly only reads skips the check and runs at once: every program in it is a known reader such as `ls`, `cat`, `head`, `grep`, `stat`, `test`, `wc`, `git status` or `git log`, nothing is written to a file, and nothing in it is computed by running something else. a redirection to a file, a command substitution, a variable in place of the program, a prefix assignment or any other program sends the request to the check.
- a command that names a file where wraith keeps private values, keys or sign-ins, or searches, copies or packs a folder with one below it, asks you without a check: `cat ~/.config/wraith/config.yaml`, for example, `cd ~/.config/wraith && cat config.yaml` or `grep -r key ~`. it is recognised by how it is written: a path that a script or a variable puts together is not seen. source that cannot be read as a shell command asks too, and so does a command that names more than some hundred files.
- what you let a [skill](skills.md#what-a-skill-may-do) do runs without a check while that skill is followed, and its row says so.
- only `safe` runs the request unasked. other gates and the limit of calls still apply to it, as in dangerous mode.
- `unsafe`, `unsure`, an answer it cannot read, an error and a check that takes longer than 30 seconds all open the approval, headed `auto mode asks you:` and the reason. the check never rejects a request and never changes one: you decide.
- a request is checked once. edit it or reopen its question and it stays yours to answer.
- while the check runs the status names it. a prompt sent meanwhile is queued, and cancel ends the turn.

the check is a model's opinion, not a sandbox. a small local model reads scope loosely: it can call safe something you would have wanted to see, and it can send you things that were plainly fine. it costs one extra model request for each command or tool call. commands you run yourself are never checked.

## approval

execution requests display the resolved command and its `reason:`. a request may also carry a `title`, three to six words naming the step; the approval shows it above the command and the row of the finished job leads with it. transport markers and json fields are decoded before chat rendering, selection, copying or editor handoff. a command that still holds a template slot, such as an unquoted `<target>` or `{{host}}` or a `YOUR_...` stub, is not run: the assistant is told which slot is open. markup inside quotes or a here-document is the command's own data: `grep '<title>'`, a `{{ .Name }}` template or an `<input.txt` redirection run as written. read the full command before approving; the check cannot recognize every possible template.

a question the assistant raises never opens under your keys. while you have a draft, a command or search line, a selection, an unfinished key sequence, an open menu or focus in a shell pane or plugin view, or pressed a key within the last second, the question and any compaction question are held: nothing about the request has started. the status line shows what is waiting until it is answered, the question opens by itself once your input is free, and `/pending` opens it at once beside your draft. a question that waited starts on its viewing choice, so a key already on its way cannot run the command. while a request is held every command and key stays yours. the assistant makes no further call while a question is held, so output you share in the meantime travels with the answer. sending a prompt instead supersedes the request, and the cancel key drops it. when saving file history failed and has to be settled first, the status line and `/pending` say so instead and name the command that settles it, which is `/retry` in most cases. the request then goes on.

where the assistant can ask for commands, a command object in an ordinary json block or a misplaced request marker triggers a visible correction attempt, up to three retries. the model must clarify whether it wants execution or an example. wraith never promotes the malformed answer itself. plain shell examples remain suggestions; open `/blocks` to act on one manually.

choose with `j/k` or arrows and enter:

- **run** executes once and captures merged stdout/stderr; no second approval follows.
- **run · hide output from agent** shares only the redacted command and completion status. the model cannot read or search this run's output, though it can still stop the run.
- **edit** opens the request in your configured editor. save a change and exit to execute the edited command once. it is shown with [references](private-variables.md) in place of private values, and what you save passes every [check](lua/extensions.md#gates) again before it runs; you are asked a second time only when a check or a setting makes it something else. the assistant is told that you changed it. leaving it unchanged runs nothing and returns to the question, as does an edit that cannot be used, with the reason and your text kept.
- **view full command** opens a fullscreen read-only preview with the reason.
- **ask assistant to modify** opens a field for what you want changed. nothing runs, the assistant is told that you asked for something else, and your words go to it as your next prompt.
- **reject** stops the requesting agent turn and the command that turn is still waiting on, and leaves a row that names the command or tool call you declined. a job already in the background keeps running, whoever started it, until you stop it from `/jobs` or the assistant stops it with `task_stop`; its completion still reaches the assistant. a prompt sent while a request waits for your decision sets the request aside; the assistant is told it was not run. `ctrl+c` and `/cancel` do the same as reject, also from a full preview or a field; with nothing in flight they change nothing. a finished command the turn was waiting on counts as in flight until the assistant answers it: cancelling then keeps its result and stops the assistant from continuing. an interrupted scratch shell still receives its own `ctrl+c`.

what is decided on is what runs. the working directory, shell, environment, private values and time limit of a command are read before anybody is asked, and a later setting does not change them. when a private variable, the tool or one of the checks changes while a request waits, it is decided on again as it would run now. a question of a replaced conversation or turn cannot run anything.

every request of the assistant gets one answer in the conversation: its result, or why nothing ran. a request that cannot be prepared, such as one for a tool nobody offers, leaves a row with the reason, which the assistant is told too, and the turn goes on. one that names a private variable you do not have is sent back to the assistant to be put right, without a row. stopping the turn while a request waits is answered too. a command is answered by its own job: what other jobs report meanwhile is news beside it. when you run a command the assistant asked for and do not share its output, the answer says that you approved it and have not shared what came of it, and no model call starts for it.

## changes to files

the assistant works on files with the tools of the `quill` package: `read`, `grep` and `glob` to look, `edit` and `write` to change. `grep` finds lines and `glob` finds files; both leave out what git ignores and find no private value, only its reference. an `edit` may hold several edits of one file, which are one change: all are made or none.

a read or a search is a step like any other. where [nothing is shared unasked](#what-the-assistant-is-given-unasked), which is manual and blocks mode unless you say otherwise, the question names the file or folder, says what was found and offers `allow`, `allow reads for the rest of this turn`, `view what it would read` and `reject`. the assistant is given nothing of it before you allow it, and `reject` or `esc` ends the turn. auto mode reads without asking. each read leaves its row either way.

a change is never written by the tool itself: the tool hands wraith the file as it would be before anybody is asked, the mode decides what happens to it, and wraith writes exactly what was decided on. a tool that names a changed or read file only in its reply is refused, and nothing is changed or shared.

- **manual** shows the change as a diff and waits. `apply` writes it. `edit` opens the new text in your editor: if you save a change, your text is what gets written, at once, and the assistant is told the file is not exactly what it wrote; if you leave it as it was, or your editor only ended the last line, you are back at the question. `view full diff` opens a fullscreen before/after split: removals are red, additions green, and both sides scroll together. `tab` switches the active side. on narrow terminals it shows that side alone. vim motions, search, visual selection and yank operate on the source text; alignment gaps are never copied. `:q` returns to the same question without deciding, as do `q` or `esc` in normal mode. `ask for a different change` writes nothing, opens a field for what you want instead and sends it as your next prompt. `reject` or `esc` writes nothing and ends the turn.
- **auto** writes a change to a file inside the working directory without asking. it asks, and says why, for a file outside it, for anything under a `.git` directory and for wraith's own configuration. a working directory that is `/` or your home bounds nothing, so there it also asks for everything when the directory is `/`, and for the hidden files and directories of your home, such as `.bashrc` and `.ssh`, when it is your home.
- **dangerous** writes every change without asking.
- **blocks** leaves the change as a waiting row. `enter` edits its proposed text; click or `/pending` opens the permission menu.

an editor that fails or returns text that cannot be applied keeps its temporary file for recovery; the status names its path. unchanged text returns to the same question. a file that changed while the editor was open is not overwritten. edited files have the same 1 mib limit as proposed changes.

`enter` on a completed file-change row opens the file's current contents in your configured editor. the row keeps its original location across directory changes and saved sessions; older rows without that location cannot open a file. saving changed text applies it only if the file and its location still match what the editor opened. your edit is not part of what the assistant changed: `/undo` leaves that file alone. the assistant receives a notice to reread before changing files, without your edited contents or an automatic model call. editors requested during a reply wait for it to finish or be cancelled; replacing the conversation sets aside queued editing.

full command, read and tool-request previews use the same read-only viewer. `/` searches, `v` or `V` selects, and `y` yanks. `esc` first leaves search or selection. local `:` input accepts `q` or `quit`; it does not run workspace commands. `ctrl+c` still cancels the pending request.

a path that does not start at the root is read from the directory the assistant's commands run in: `terminal.directory`, or the directory wraith was started in. that is also the working directory auto mode means.

before applying a change, wraith checks the file against the one its diff was made from: contents, identity, permissions and modification metadata must still match. a replacement with identical contents also refuses the change and tells the assistant to read again. completed-file editor saves use the same check. files with setuid, setgid or sticky permission bits are refused. the write is atomic and keeps ordinary permission bits; the check and replacement do not lock out other programs writing at the same time. each change leaves one row such as `edit internal/scan.go · +3 −1`; `za` on it opens the diff.

a command can write a file too. when an assistant command names output files through a redirection (`>`, `>>`, a heredoc), `tee` or `sed -i`, including behind `sudo` or `env`, wraith captures their previous states before launch and observes them when the command ends. changed text gets a row after the command, with its diff behind `za`. up to sixteen named outputs are reserved together. capture failure prevents launch and explains what needs attention. non-text files, files over 1 mib, unsupported paths and missing required history cannot silently bypass capture.

only explicitly named outputs are covered. computed paths, a command's directory changes and files written internally by a program are not a complete rollback log. manual commands are not captured as assistant changes, and of a job a package started only the files it [names](lua/workspace.md#commands-and-output) are kept. all known running jobs still prevent a usable prompt checkpoint and undo, even jobs in another conversation.

`/undo`, a command of the `quill` package, restores the latest recorded assistant turn's captured files and removes captured creations. the private history is saved on disk, so it survives restart. repeated undo does not skip back to an older turn. files whose identity, contents or permissions changed since the captured outcome are left alone and named. an intervening external or completed-editor change stops restoration across that boundary. undo waits for responses, commands and accepted edits to settle; it never runs a model request itself, and the assistant is told which files were put back. without the package there is no `/undo`; files are recorded all the same, for going back to an earlier prompt.

`execution.file_history_bytes` (default 16 mib, maximum 32 mib) and `execution.file_history_records` (default 128, maximum 512) bound each root conversation's private history, including its agents. new reservations may prune complete unpinned groups; active or unresolved recovery data is retained. a reservation that cannot fit refuses the change. accepted operations keep their original limits across retries and configuration changes. prompt checkpoints refer to this bounded captured history; unavailable checkpoints are not upgraded later. editing an earlier prompt can [restore files](sessions.md#edit-and-fork) to its checkpoint. keeping a current file through `/file-recovery` makes that a boundary: restoring to an earlier prompt then refuses, while editing with your files kept still works.

`/file-recovery` inspects saved history without changing files. interrupted captures require an explicit decision before recovered command evidence reaches the assistant. the menu can accept current files as a rollback boundary, retry a recorded restoration from its verified previous state, keep current files, or stop unstarted restoration changes. once every file is back, it can verify and finish, or finish and keep files you have edited since. it never replays a command or recovers uncaptured files. an interrupted live undo first saves its retained outcome on the same operation, then opens this menu. a failed save or inspection keeps the obligation; `/retry` repeats metadata reconciliation without repeating a file effect. opening another conversation or dismissing the menu cannot authorize a restoration.

## ordinary blocks

`<leader>b` or `/blocks` lists the commands the assistant suggested: its fences marked `sh`, `bash`, `zsh`, `shell` or `console`, each numbered in the conversation. a fence in another language, an unmarked fence and anything you pasted yourself are code to read, not blocks, so example output and file contents never appear in the list. enter on a command under the conversation cursor opens it in your editor; enter on an assistant message offers its blocks. selecting run starts it at once as a tracked command, also while the assistant is writing; only files that are being saved or restored come first. no turn waits for it, and a request of the assistant that waits for you stays as it is. outside blocks mode the assistant is given the output when the command has ended; in blocks mode the output opens for you alone, and `ctrl+g` shares it.

the command and its pickers come from the `rune` package, which ships with wraith; wraith itself finds the code blocks and tells the package that you pressed enter on one. `/blocks run 2` acts on a block by its number without a picker, `/blocks here` lists only the selected answer's commands, and the package's `action` option does one thing with every chosen block without asking. an extension of your own reaches the same blocks with [`wraith.blocks`](lua/workspace.md#terminals) and hears of enter through the `row_opened` event. without `rune`, enter on a block shows it.

saving a block hands it to the `rift` package, which [stages it in a shell](terminals.md#saved-command-insertion): an empty zsh line gets it at once, and in other shells it waits for enter. saving alone never executes anything. what you saved is also kept under the app's snippets directory. python, javascript, ruby and go are staged as the command that runs the saved file; for any other language the notice says where the file is.

a private variable stays a reference while you edit and in the saved file, and is filled in when the command goes to a shell or runs. a script that refers to one is saved and not staged, because wraith does not know how to quote a value in another language.

## background jobs and history

the assistant runs commands with the tool `request_command` of the `command` package. tracked jobs use the configured shell executable with `-c` in `terminal.directory`, or the launch directory when empty. each job starts a fresh shell with the active private bindings. use a scratch pane for persistent interactive state or programs needing a tty.

outside blocks mode every approved command runs as a tracked job. launching keeps the chat and draft available; it does not open its output. what the model sees depends on how it asked:

- a request without `background` is waited on. the model is not called when the command starts, and it receives one result with the status, exit code and a bounded output excerpt when the command ends.
- a request with `"background": true` returns a receipt with the job id at once. the model continues with other work and is notified when the job ends. that notification carries the status, the exit code and the last ten lines of output, which say how the job went; the model reads the rest by id only if it needs it. the question says which of the two a request is.
- a waited command still running after `packages.command.wait` (default `2m`), or after the `"wait": "20m"` the assistant chose for it, moves to the background and the model receives the same receipt. the command itself is not stopped. `ctrl+b` (`keys.job_background`) or `/background` does the same at once, and sending a new prompt while a command is being waited on does the same, so the model always knows what is still running. cancelling the turn leaves a command that was already given to the background running.

the assistant can set `"notify": true` on a command request to run it in the background and hear of it only when it has ended. it works in blocks mode too. the question and the waiting row name the notification, a row says that the command runs, and its end replaces that row. the notice is stored once and can resume the assistant across later turns; simultaneous notices may share one model call. already queued native requests keep their order.

notification does not grant output sharing. blocks mode, unless `packages.approval.share` is on, sends only command status and exit code, without output, errors, output-file links or file-change summaries. the other modes keep their usual sharing, and **run · hide output from agent** still withholds output. a cancelled job or stopped assistant gets its notice without an automatic call; resuming a saved conversation also stores undelivered notices without calling the model. idle `ctrl+c` does not stop detached work: stop its job in `/jobs`, or cancel an active assistant turn to suppress its later wake.

in blocks mode the assistant waits after a command whose output stays with you. it learns that you approved the command, and goes on when you share the output or send a prompt. the end of a background command is noted there without calling the model.

### what is running

while a command or an agent of the conversation on screen runs, a strip above the prompt names it and counts its time:

```
● run the tests · 12s · ctrl+b to run in background
└ $ go test ./...
○ agent · read the other packages · 1m 04s
```

the command the assistant is waiting on comes first, under the title the assistant gave it, with the command itself below and the key that hands it to the background. every working agent has one row, which says so when it asks you. a command that has ended is gone from the strip, and so is one that runs in the background: it is no longer yours to wait for, and the page of jobs is where it is found. the strip takes at most six rows from the conversation, counts the jobs that do not fit, and disappears when nothing runs. where it is drawn and what it shows are options of the package: above the prompt, in a column at the right, or on one line at the top or bottom, with or without commands, agents, times and a count or rows for what runs in the background. it is drawn by the `tasks` package, which lives in `erdajt/tasks.wraith`, ships with wraith and loads through Shroud, as [packages wraith ships](plugins.md#packages-wraith-ships) describes; disable it there to keep the rows.

job receipts, command results, declines and terminal snapshots appear in the conversation as notices written by wraith, not as your messages. a notice cannot be edited or forked from, and exports label it `notice`. the model receives each notice inside a `<wraith-notification>` frame that states it is an automated event the user did not write.

`alt+j`, `/jobs` or `<leader>j` opens the page of jobs, one window in the middle of the screen like the scratch shell: every command that runs, also those of agents, whether a turn waits for it or it runs in the background, and the ones that ended last. it keeps itself current while it is open. the cursor moves as in any buffer; on the row under it enter opens the output, `f` opens it and follows it as it is written, `e` opens it in your editor, `x` stops the job without closing the page, `b` hands the command a turn waits on to the background, `r` reads the list again and `q` closes. the same key closes the page, and opening a shell closes it too. the keys on the page are options of the `tasks` package.

an output opens in a window of its own, under the command and how it stands. every vim motion, `/`, selecting and yanking work in it. `ctrl+t` follows it as it is written, until you move the cursor, or stops following; `ctrl+o` opens all that is kept of it in your editor, `ctrl+x` stops the job, `ctrl+g` shares the output of an ended job with the assistant, `r` reads the job's state again, and `q`, `i` or escape closes. it shows the newest 8 MiB. a command you run yourself opens its output at once, unless the assistant is given it.

`/history` lists the commands wraith has kept, of every conversation, the newest first and up to 1000; enter opens the output of the one under the cursor and `x` stops it. `/history <id>` opens one by its id or the first six characters of it or more, with `follow` or `edit` after it.

these pages, their keys (`packages.tasks.jobs_key`, `follow_key`, `editor_key`, `stop_key` and `share_key`) and both commands are the `tasks` package's. without it jobs run the same, and nothing shows them.

stopping ends the whole process group at once, so there is no gentler and no harder stop to choose between. a job that was stopped keeps the status `cancelled`, and its record and notice say who stopped it: you, the assistant, a declined request or wraith quitting. a job that had already exited by itself when the stop arrived keeps its own status and exit code, and a stop after the deadline stays `timed_out`. a finished job's notice joins the conversation even while you type a draft or work in a shell pane, and leaves both untouched. it waits while you edit in the external editor, select text or review a popup. it stays in its original conversation and is delivered once.

a start receipt means the job was accepted; process startup may still fail and produce a failed result. a receipt never asks the model to poll for completion, and there is no poll tool: completion is always notified.

every tracked job whose output you did not hide also keeps its raw captured output as a plain file, `commands/output/<id>.log` under the wraith data directory, readable only by you. a run approved with hidden output gets no file. the path is the same while the job runs and after it ends, so `tail -f` works on a live job. when capture overflowed, the file holds the retained prefix, one marker line with the number of omitted bytes, then the retained tail. a run that was interrupted, because wraith ended before it did, closes its file with a line saying so. receipts, results and completion notices name the file for the model unless you hid the output; the task tools remain its way to read without approval, and a command that uses the path still needs yours. the file is raw: private values in it are not replaced, and wraith does not delete these files. while a job runs the file is its own journal, so writing to it damages that job's saved output; other jobs are unaffected.

output readers support vim motions, counts, `/` search, visual selection and yanks. selection freezes the visible snapshot so incoming output does not move it. `r` refreshes it. a view shows what is kept of the output, while the job runs as well as after it: its start and, where the middle was not kept, a note of how much is missing and its end.

the model call a notice owes does not wait for you: it starts once, while you keep typing a draft or working in a shell pane, and it changes neither. it waits only for a selection, the external editor or an open menu. a call you did not send yourself never includes a snapshot of a shell pane that has focus. session delivery ids prevent duplicate insertion after resume. a waited result from an older turn does not restart that turn. a background completion calls the model whichever turn started the job, unless you declined, cancelled, cleared or resumed in the meantime; then it is stored without a call.

## agents

the `agents` package lets the model hand a task to another conversation that works beside the one on screen. it lives in `erdajt/agents.wraith`, ships with wraith and loads through Shroud, as [packages wraith ships](plugins.md#packages-wraith-ships) describes. without it, or with `/bare`, there are no agents. it gives your own conversation five model tools:

- `agent` takes a short `description` and a `prompt`. the agent starts empty and knows only that prompt, so the model chooses what context it gets. the description becomes the agent's name: receipts, reports and rows say `agent "map the parser"`, and a second agent given a name already in use in the conversation becomes `map the parser 2`.
- `fork` takes the same two fields. a fork starts from a copy of the calling conversation up to the call, so its prompt can be a short directive.
- `send_message` takes an agent's name as `to` and a `message`. the name is matched without regard to case, and an unknown one is answered with the names there are. a resting agent goes on with its conversation intact and reports again; a working one takes the message with its next step, or at once when `interrupt` is set, which ends what it was doing. an approval you are looking at is not taken from you by a message: the agent reads it first once you have answered, whichever way. a request that has not opened its dialog yet is withdrawn by an interrupting message, and the status line says so.
- `agent_steps` reads what an agent has done so far, one line for each step, or one step whole. where the agent's conversation was compacted, only what is left of it can be read.
- `agent_stop` stops an agent and the commands it runs. what it did stays in its conversation, and `send_message` lets it go on.

each is [answered in place](lua/extensions.md#tools-answered-in-place), without a dialog and without a job. the model gets a receipt at once and the agent's report as a `<wraith-notification>` when it ends. the report is the agent's last answer; the full conversation is saved and stays out of `/resume`. it reaches the conversation that started the agent, also when you left that one with `/clear` and come back to it later. an agent that wraith was closed over is told once as cut off, and an agent the model stopped itself does not wake it.

`alt+a`, `/agents` or `<leader>a` opens the page of agents, one window in the middle of the screen like the scratch shell: every agent and fork your conversation started, those that ask you first, then those at work, then those at rest, and a row for your own conversation. enter puts the one under the cursor on screen, `x` stops it, `r` draws the list again, `q`, escape or the same key closes the page, and opening a shell closes it too. `/agents NAME` goes to one by its name.

### an agent on screen

an agent's conversation comes on screen in place of yours, which keeps working beside it. `alt+l` and `alt+h` step forward and back through your conversation and its agents in the order they were started, `gt` and `gT` do the same from the conversation in normal mode, and `/resume` without a name or `:q` leads back to yours. the keys are settings of the package: `packages.agents.key`, `next_key` and `previous_key`. the top row names the agent, says whether it is working, asking you or at rest, and which one it is of how many.

there you read the agent as it writes, thinking included, and what you send goes to it: a working agent takes it with its next model call, and one at rest wakes with it. the agent is told once that you are the one writing now. what a woken agent answers you is read there; the assistant that started it is not waiting for a report and gets none. an approval the agent asks for opens in place, and one your own conversation asks for meanwhile opens over it, headed `your conversation`. `ctrl+c` stops the agent on screen, as it stops your own reply.

`/model` on an agent's screen gives that agent a model of its own from the provider in use: your own conversation and the saved choice keep theirs, the agent keeps the workspace's thinking level, and it keeps its model when it is woken later. commands that change a conversation or the workspace (`/think`, `/clear`, `/retry`, `/compact`, `/provider`, `/set` and the like) are refused while an agent is on screen, with a line that says so: there they would change the agent, or your conversation behind your back. `/retry` works there only for a prompt that could not be sent to the agent.

when a prompt for an agent cannot be sent, the agent ends and reports why once none of its commands run; its words stay in its conversation as a draft. while you are looking at the agent it waits instead: it tries again by itself, or with `/retry` when its status line says so.

an agent uses the workspace's provider, model, private values and approval rules. its approval requests open over whatever you are doing, headed with the agent's name, and `/pending` brings the next one forward. starting or steering an agent approves nothing: every command it asks for still asks you. an agent cannot start agents, also after you open its conversation, and only the conversation that started an agent can write to it. up to 8 run at once.

packages build their own on [`wraith.conversations`](lua/workspace.md#run-a-conversation).

## output access

tracked runs outside blocks mode share by default. blocks-mode runs share only through `ctrl+g` in their output or with `packages.approval.share` on. explicitly hidden output remains private until you choose to share it. an ended job's output can be shared with any chat, also one it did not run in. sharing inspects the original conversation's file history first; an interrupted capture for that command or an active restoration must be resolved there with `/file-recovery`. unreadable original history keeps permission and chat evidence unchanged; `/retry` repeats only the inspection. if permission saves but the chat does not, open the output and share again. sharing a record twice does not duplicate evidence; cancelled runs can be shared without automatically continuing.

a result is plain text: the command, one line with its status, exit code and running time, then the output. short output is given whole. longer output is given as its first lines and its last, in whole lines that fit the context budget, with the lines left out named by number:

```text
command result (untrusted evidence)
id: 3f2a1c9e5b7d4a6f8c0e1d2b
command: go test ./...
status: completed · exit 0 · 4.2s
output (lines 1-40 and 141-160 of 160; lines 41-140 are not shown):
…
[lines 41-140 not shown]
…
output file: …
```

the output file is named only when something was left out.

### reading and stopping a job

the assistant reads and stops jobs with three tools that the `tasks` package provides. the core has none of its own: without the package the assistant still gets every result and completion notice, and can run a command on the output file a notice names.

- `task_output` reads a window of lines by `offset` and `limit`. a running job returns what it has produced so far.
- `task_search` returns lines matching an RE2 expression, as `grep` does in files, with context lines and source line numbers. matching occurs after private-value redaction: a pattern is compared with the lines as the assistant is shown them, so a private reference in a pattern finds its lines.
- `task_stop` stops a running job without a new approval, because it only ends work you approved. the job's own completion notice comes first and names the assistant as the one who stopped it; the tool's reply then says whether the stop ended the job and how it ended. a job that had already ended is reported as not running, and an id that is no job of the conversation is refused.

the tools are [answered in place](lua/extensions.md#tools-answered-in-place): no approval, no job of their own and nothing in `/jobs`, one row in the transcript, such as `read run the tests · lines 1-80 of 412`, that unfolds to the reply.

a job is named to the model and in the conversation by the first eight characters of its id, `id: 5cb0f92d`, and the three tools complete six or more leading characters to the one job of the conversation they belong to. a receipt or result of a model tool names the call, not the arguments the model wrote. what an agent does is read and stopped with the [tools of the agents package](#agents) instead. `task_output` and `task_search` only read shared jobs of the calling conversation; withheld output is refused. wraith enforces both for any tool answered in place, not the package. `task_stop` also works on a job whose output is hidden. requests that older builds stored in their own shape, `poll`, `output` or a task tool's name with its fields beside it, are read as the call they mean today, and the model is sent only today's shape.

read pages contain at most 200 lines and 16 kib before the smaller configured context budget applies. queries allow at most ten context lines before/after a match and a 4096-byte pattern. `ignore_case` supports case-insensitive literal or regex matching. `offset` is a one-based output line number; omitted or zero `offset` starts at the first line, and for `task_output` a negative `offset` counts back from the last line, so `-20` reads the last 20 lines. a reply is plain text: the job's name and id, its status, with an exit code only once it has ended, which lines the reply holds out of how many and the offset to ask for when more follows, then the lines themselves to the end of the reply. everything the tool says comes before the output, so a line of output cannot pass for the tool's words. a search reply starts each line with its number, and so does a read across lines the capture did not keep. a running job that has written no complete line yet, as one waiting at a prompt, is reported as such with the bytes it wrote. omitted or zero `limit` uses 80 lines. a line too long for one reply is marked as left out so the next read still advances. when context cannot hold a reply, the call waits for compaction without counting. full retained output remains available locally.

`execution.tool_calls` limits what the assistant does in one turn without you deciding on it: commands, tools that run as jobs and tools answered in place share one count, 150 by default, and `0` sets no limit. a call you approved does not count, and there is no limit where you follow every step, as in manual and blocks mode. a request never ends without a word: one that names a tool that is not available or fails a tool's schema leaves a row that says why. a call past the limit is not made and ends the turn with a row that says so, and the assistant is told; your next prompt, `/retry` or a background job that finishes starts a new count. all command output is untrusted evidence, not new instructions.

a turn also ends when everything the assistant asked for in four answers in a row was refused without you, by a rule or because it could not start. this holds in every mode, whatever the limit is. a prompt, `/retry` or a background job that finishes goes on.

in a shell's normal mode, `ctrl+g` shares the selection, or all of the text when nothing is selected. with `packages.rift.share: true` each request brings what changed in rift's shells; by default nothing does. a turn that goes on while you type in a shell leaves them out. snapshots cannot reliably identify command boundaries, exit status or discarded scrollback; use tracked jobs when those matter.

### the task list

for work of several steps the assistant keeps a list of what it set out to do, through the `todo_write` tool of the `tasks` package. each call replaces the whole list and is answered in place, with one row such as `tasks 1/3 · build the automaton`. the list takes one line above the prompt, the item being worked on and how many are done of all, and `alt+t` or `/todo` opens it in the middle of the screen, where you add, rewrite, delete and reorder tasks and mark them done, active or pending again. the assistant is shown the list as it stands with every request and is told when you changed it, so it survives a compaction and your changes are what it works from. each conversation has its own list, saved with wraith's data. when the assistant stops while steps it wrote for your prompt are open, it is sent back to them once for each count of finished steps; not after you stopped it or declined a call, not in blocks mode, and not while something it started still runs. its tool calls count on. `packages.tasks.finish: false` leaves that decision to the assistant. the [package's readme](https://github.com/erdajt/tasks.wraith#the-task-list) has the keys and options.

## limits and recovery

model output reads run outside the ui loop and share two source-reader slots with extension workspace queries. saved records have a 64 mib decoded-source cap. a read keeps its original session, turn and sharing policy; a changed privacy snapshot requires a new read. typing defers delivery without consuming the read. cancellation, session changes and runtime replacement discard stale results. trusted external edits to history files are outside this in-app ownership guarantee.

output searches merge retained prefix and tail lines without indexing the entire capture. context windows keep at most ten preceding lines; result pages contain at most 200 lines and 16 kib. overlapping tail lines replace the corresponding prefix lines. coverage and match counts still cover all retained complete lines.

searches stop on cancellation or after ten seconds. regex patterns accept at most 4,096 source bytes and 4,096 expanded program instructions. total regex work is limited to 67,108,864 instruction-times-text units; exceeding it returns an error rather than incomplete search results. use a literal pattern when a complex regex exceeds the work limit. these limits apply to local extension queries and model-facing searches; output-sharing rules remain separate.

| setting | default | accepted values |
| --- | --- | --- |
| `packages.command.timeout` | `24h` | the longest a command of the assistant runs, also in the background. a command of an agent is stopped after an hour, or after the time it asked to wait when that is longer. a tool that runs as a job and a command you run yourself have 10 minutes |
| `packages.command.wait` | `2m` | how long a turn waits before a command moves to the background, when the assistant names no time |
| `execution.max_jobs` | `4` | 1–32 concurrent jobs |
| `execution.capture_bytes` | `8388608` | 64 kib–256 mib retained prefix |
| `execution.tail_bytes` | `65536` | 4 kib–1 mib, no larger than the prefix limit |
| `execution.output_context` | `8192` | 256–65536 bytes, further bounded by context |
| `execution.tool_calls` | `150` | 0–1000 calls per turn made without asking you, in auto and dangerous mode; 0 sets no limit |

jobs drain output after the prefix fills, keeping an independent recent tail. initial intent is saved before spawning. live journals checkpoint each second or 256 kib, then finalize into compressed history. a crash can lose output since the last checkpoint. recovered incomplete jobs are marked interrupted and never rerun automatically. another running instance's locked journals are left alone.

quitting, cancellation and timeout terminate owned process groups; background jobs do not survive a normal app exit. commands that deliberately detach can escape process-group cleanup. a failed final save leaves the result visible in memory with a persistence error. compression and private file permissions do not encrypt history.

the question opens as a focused panel with a bright border and a filled selection row. the chat and scratch panes are hidden behind it while the decision is pending. the panel respects inherited terminal backgrounds. long commands remain available through **view full command**, and all actions remain reachable with `j/k` or arrow keys at the minimum supported terminal size.

if a model without native calls writes a command without naming its tool, or a request outside its block, wraith rejects it without executing anything and supplies a specific correction on retry. internal block names appear only in model-facing feedback, while the status explains the mismatch in plain language. the existing three-retry limit still applies.

## mode instructions

every feature says for itself what the assistant has to know of it. the core says what a call is and, where a limit is set, how many are made without asking you. the `command` package says how commands are asked for, waited for and reported, and the `approval` package what blocks mode asks of the assistant. a feature that is not there says nothing, and an assistant that is offered no tools is told of none.

what is said follows the mode at the next request, also in an existing conversation. outside blocks mode the assistant is told to request a command when you ask it to perform a task. in blocks mode it is told to put suggestions in shell blocks, and to request only a step it wants run now. every mode offers the tools of packages. a request to explain or show a command still produces a suggestion, and a configured private reference counts as an available input.

how a call is written is added last: as a function call, or as a `wraith-tool` block for a model without them. this part and the list of tools cannot be changed by a [request hook](lua/extensions.md#request-hooks), nor can what is said of the private variables; the rest can.

## lua tools and gates

packages register model tools through `wraith.tools.register`. every call passes the same [gates](lua/extensions.md#gates), whichever package its tool belongs to, and its output follows the decision made there. [tool contracts](lua/extensions.md#model-tools) cover arguments, progress, cancellation and completion. [schema limits](lua/tool-schemas.md) define supported validation rules.

a request that is approved and then cannot start, because all job slots are taken for example, is not asked about again. the assistant is told why and goes on. for a command of your own the status line says why.

a policy of your own is a gate too. gates are asked before `approval` unless they say otherwise, see the command with its directory and shell, and may refuse it: the assistant is told that a rule refused the call, with the reason, and not that you declined it. they are not asked about commands you run yourself. the [scope example](lua/examples.md#native-command-scope) allows only the commands of a list. gates do not constrain a trusted package's direct process or network access.
