# sessions and recovery

plain `wraith` creates a new conversation in the current directory. `/clear` does the same inside the app, retaining the old session. there is no `--new` flag.

## titles

a conversation is listed under the first words you wrote until the model has named it. once a reply has ended and asks for nothing more, wraith asks the conversation's model for a title of three to six words from what was said so far. the request is a model call of its own: on a local model that serves one request at a time, a prompt you send in that moment waits for it. a conversation with nothing to name yet, such as a greeting, is asked about again after the next reply, three times at most for one conversation. when the request fails the first words stay. `titles: false` turns the requests off. agents keep the name the assistant gave them, and a fork or a restored conversation keeps the title it was made from.

## conversations from an earlier wraith

calls to commands and tools used to stand inside the text of an answer; they are now kept beside it. an earlier conversation is converted when it is read. before it is saved for the first time in the new form, its file is copied to `sessions/v1/` under the data directory, and when the copy fails the conversation is not saved. an answer that cannot be read clearly keeps its text. an earlier wraith does not open a converted conversation: to go back, put the copy in the place of the file in `sessions/`. when wraith removes a conversation, its copies go with it.

## resume

```sh
wraith --resume
wraith --resume SESSION_ID
wraith sessions
```

```text
/resume
/resume SESSION_ID
```

without an id, resume opens a picker. use arrows or `j/k`, `/` to filter, and enter to select. only conversations from the current canonical directory appear. launching through a symlink to the same directory still matches.

unreadable session files produce a warning while healthy sessions remain selectable. `wraith sessions` prints readable entries and returns an error listing damaged files. the files stay untouched; restore them from backup or inspect a copy before attempting recovery.

an invalid id reports `invalid session id` and starts fresh; a conversation that has started agents stays, as their names are for `/agents NAME`. an id from another directory reports where the original conversation occurred and starts fresh. change to that directory before resuming. sessions without a recorded directory can be exported but are not assigned to a directory implicitly.

resume restores the recorded provider and model. explicit startup `--provider` and `--model` flags can override them. the profile must still exist in the config. conversation-scoped variables return with their session; directory and global variables follow their own scopes.

## unsent drafts

`:wq` saves the exact prompt and quits. resuming restores it into the input field without sending it. drafts are stored separately from messages and are excluded from model requests. a positional startup prompt overrides the restored draft, including when selecting a session from the resume picker.

`:q` closes one conversation window or exits the last. `:qa` exits all windows. the windows share one prompt, so closing one of several keeps your draft and asks nothing. a nonempty prompt blocks only leaving wraith; `:q!` and `:qa!` discard it explicitly. `:q!` empties the prompt of all windows, also when it closes only one of them. `:w` and `:w!` send the prompt. save failures keep the input and windows open. submitting a saved draft removes its stored copy in the same write that adds the user message.

queued agent prompts also block quitting. a quit refused because of them changes nothing, and they are still sent. a queued prompt of your own returns to the draft. `:wq` saves each agent's unsent words in its own conversation; if a save fails, already saved drafts stay saved and the remaining input stays open. stopping an agent saves its queued words without sending them. if that save fails, the agent remains available so you can recover its input.

sending briefly queues the prompt while wraith prepares its local history. typing remains available. the queued words are saved before the model starts or an older request is withdrawn. if preparation or saving fails, the words remain queued; `/retry` tries again, and cancel returns them to the draft. if the context no longer fits, adjust it and retry, or cancel before editing or compacting.

`/agents NAME` opens an agent with its saved draft when the input is empty. if another draft is present, it stays untouched: finish or clear it, then open the agent again. watching another conversation preserves the recovered draft's owner for save-and-quit. sending it to the agent consumes its saved copy only after the conversation is saved. an agent with recovered unsent input cannot be independently resumed until that input is sent or cleared.

## edit and fork

select a user message in the conversation and press `ctrl+e`. the confirmation explains that editing forks the chat at that point. accepting creates a new session with the earlier messages and places the selected prompt in the input. later messages are absent from the fork; the original session retains them.

each choice opens in the draft or in your editor. `keep files` leaves your code as it is. `restore files` first puts back the file changes wraith recorded since that prompt, including ones made by agents, and removes files it recorded being created; anything else you changed stays. every file is checked before the first is written: if one was changed since, nothing is restored, the menu names the file and you can still edit while keeping files. the original conversation records what went back; reopening it does not bring the later versions back. nothing is sent until you send it.

files cannot be restored to a prompt that was copied into a fork, was sent while a command or file edit was still running, or is older than the kept [file history](execution.md#changes-to-files); the menu says why. after an interrupted restore, `/file-recovery` finishes or stops it, and editing the prompt again puts back what is left.

editing an assistant message uses the configured external editor. the previous session is archived before the replacement is saved. saving assistant text changes local conversation content; it does not rerun the model automatically.

new chats, forks and archive restores receive new ids and do not copy conversation-scoped variables. inherited directory/global bindings remain available.

## interrupted responses

received text is saved when generation is interrupted. `/retry` repeats an interrupted request; `/cancel` stops model work, stops every agent the conversation started and invalidates pending approval; escape pressed twice in normal mode does the same unless `escape_cancels` is off. the cancel key ends the reply on screen alone. rejecting a model command stops that agent turn. tracked commands have separate lifecycle and recovery rules in [execution](execution.md).

## export

```text
/export
/export /tmp/review.md
```

```sh
wraith export SESSION_ID > review.md
```

exports are markdown and redact registered private values. they contain the active context, including compacted state. use an archive when you need the full pre-compaction transcript. exporting does not mutate the saved session or grant permission to resume it from another directory.

## archives

`/archives` lists originals for the current conversation. choose one to restore it into a new session. `/restore filename.json.gz` restores a specific archive. the original archive remains unchanged.

compaction writes both an immutable archive and a recovery cache before asking for a summary. a failed replacement leaves the original active. assistant edits also archive the source first. see [context](context.md) for the transaction, retry policy and preservation limits.

## storage and backups

| root | what to keep |
| --- | --- |
| `~/.local/share/wraith` | sessions, archives, command records, input history, snippets and exports |
| `~/.config/wraith` | config, instructions, scoped variables and retained-value redaction journal |
| `~/.cache/wraith` | recovery copies, failed edits, superseded replies and local ollama log |

back up config and data together if you want to preserve private-variable redaction across old conversations. losing the retained-value journal can prevent requests from safely proceeding. files may contain local values even when provider-bound text is redacted.

stop wraith before copying the complete storage tree. one interactive writer owns a data directory. `--config-dir`, `--data-dir` and `--cache-dir` can isolate separate installations or test workspaces. gzip files use private permissions; they are not encrypted. archives and command history are not pruned automatically.
