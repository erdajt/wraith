# private variables

private variables let a model refer to something by name while wraith keeps the value local. the model receives names and attached descriptions, is told when a name has none, uses `wraith::NAME` in prose or commands, and sees the same markers in shared command output. the local transcript and approval preview substitute values in green.

the `veil` package keeps them, and nothing is sent before it is loaded. it ships with wraith; another package can [say which private values there are](lua/extensions.md#saying-which-values-a-conversation-has) in its place. `enabled = false` turns it off by name, and [`/bare`](plugins.md#going-on-without-packages) runs without it: then nothing is filled in, `TOKEN=secret` is an ordinary prompt, and a value in the conversation is sent as it stands.

## create and manage

```text
/env
/env edit
/env set SERVICE_HOST=app.example.test
/env unset SERVICE_HOST
/env conversation
/env directory
/env global
/env global edit
```

a prompt that begins like an assignment, `SERVICE_HOST=app.example.test`, creates a binding in the configured scope and is never sent, also when it is not a valid one: then it comes back into the prompt. assignments and `/env` commands are excluded from input recall. they work while a reply is written, and hold from the next request or command on.

`/env` opens a page with local values; enter shows what the assistant is told of the one under the cursor, `n` or `e` opens the configured editor, `d` removes a binding, and `g` chooses the scope. the keys are [settings](configuration.md): `packages.veil.edit_key`, `new_key`, `remove_key` and `scope_key`, read when the package loads.

choose where a new binding is kept in `/settings`, or directly:

```text
/set packages.veil.scope conversation
/set packages.veil.scope directory
/set packages.veil.scope global
```

| scope | persistence |
| --- | --- |
| `conversation` | only this conversation, including resume |
| `directory` | all chats launched in the same canonical directory; default |
| `global` | always keep across conversations and directories |

changing the setting affects future assignments and default editor selection. existing bindings are not copied or moved. `/env conversation`, `/env directory` and `/env global` manage a scope explicitly without changing the default. conversation bindings override directory bindings, which override global bindings with the same name. new chats, forks and archive restores start with no conversation bindings; their directory/global defaults remain available. a chat is saved with its first message: one you leave before that cannot be resumed, and its variables are never used again.

directory bindings use the canonical launch directory. global changes require confirmation because they affect every directory. removing a directory override reveals any global binding. saving in the editor validates the complete file. an invalid edit, or one of a file that changed meanwhile, leaves the active configuration unchanged; opening the scope again brings your text back.

```dotenv
# where the service answers
SERVICE_HOST=app.example.test

// for those who run the service
ADMIN_HOST=admin.example.test // the settings page is there

/* where finished reports go */
REPORT_URL="https://reports.example.test/path#fragment"
```

comments attach on the same line or directly above an assignment. a blank line detaches preceding comments. `#`, `//` and `/* ... */` are accepted outside quotes when preceded by whitespace or at the start of a line. urls containing `://` are preserved. block comments may span lines but cannot nest. comments are what the assistant is told of a name, after redaction.

names match `[A-Z_][A-Z0-9_]*`, at most 64 bytes. each scope allows 128 bindings, values up to 16 kib and descriptions up to 4 kib, within a 256 kib file. values must be nonempty and contain no control characters or reserved `wraith::` prefix. quoted values are literal; double quotes permit only escaped quotes and backslashes. no shell interpolation, command substitution or dotenv expansion is performed. the names and comments in force together take at most 32 kib.

## commands and model requests

the model is told about `wraith::` references only when a variable is set, and then by the names you gave: with none set it hears nothing of them. a request that names a variable nobody set is not run, and the model is told which variables there are, or that there are none and that it should write the real value or ask you. a reply that only mentions such a name in prose is shown as written.

approved shell commands resolve markers as literal arguments, assignments or supported redirection words. the shell parser rejects unsafe locations such as an executable name, heredoc or ambiguous expansion. metacharacters inside a value cannot become new shell syntax. a command that a shell could read in another way than the parser, such as one with windows line ends, is refused. copying a shell block resolves private arguments with shell quoting while the stored conversation keeps markers. approval freezes the resolved command and bindings; editing sees plain command text, and saving authorizes that edited command.

new scratch shells and approved tracked jobs receive active bindings in their environment. existing scratch shells retain their original environment until restarted. non-shell source blocks resolve references for editor review rather than guessing the source language's quoting rules.

provider requests, shared output and compaction inputs pass through the privacy boundary. registered literal values and supported JSON, URL and shell-quoted forms are replaced with markers. a compaction replaces them before it cuts a message, so its memory holds references; one to a variable you rename or remove later stays under its old name. old bindings remain in a local redaction journal after removal or rotation. a value one conversation knows is hidden in every other as well until wraith exits, but only its own conversation can fill it in. a number in a provider's `extra` cannot hold a marker, so a request is refused when one equals a whole private value, old values included; change or remove that number. neither can the name of a tool: an earlier call whose name holds a private value is left out of the request, and a tool offered under such a name refuses it. model-facing searches operate on redacted output. CLI provider processes have registered names and environment values containing private literals removed; conflicting authentication or routing configuration fails locally rather than silently changing credentials.

installed Lua plugins are trusted local code. gates see references instead of values, but plugins can read local files or make their own network requests. the privacy boundary protects native model requests; it does not prevent an installed plugin from transmitting data directly. see [gates](lua/extensions.md#gates) and [Lua authority](plugins.md#runtime-boundaries).

saved file-change rows retain the original absolute file path as local metadata, even if private bindings or the working directory later change. this metadata is excluded from model messages and markdown exports.

this is exact-value redaction, not general anonymization: arbitrary encodings, substrings, tool transformations and partial terminal selections can evade matching. comments are intended to be shared, so describe purpose without adding unrelated secrets. local files, editor buffers, command history may contain values; both CLI and in-app exports redact registered values by default. compression is not encryption.

a value that is also an ordinary word can stop every request. the names and descriptions of [tools](lua/extensions.md) are sent as they are, so a value that stands in one of them, such as `shell` or `path`, sends nothing: the status line says that a private variable collides with a tool. give the variable another value, or keep such a word out of your variables.

## invalid references and retries

text streams as it arrives. a marker split across chunks is buffered only until its name can be validated. unknown names, malformed references and invalid execution requests cancel that attempt. the UI shows `retrying 1/3` with the validation reason while the replacement response streams.

corrective requests include the original task, a bounded rejected excerpt, the failure and the valid inventory. there are at most three retries after the initial attempt. exhausted responses remain visible as interrupted text with no automatic actions; unresolved commands can be edited manually. transport failures and cancellation are not retried as variable mistakes.

superseded attempts are compressed under `~/.cache/wraith/repairs/archives/`, separate from accepted chat history. they are not automatically pruned. variables live under `~/.config/wraith/variables/`: `global.env`, `directories/<directory-hash>.env`, `conversations/<session-id>.env` and `state.json` for accepted/retained bindings. a `.gitignore` there keeps them out of a git repository around the folder. back up this directory together; a missing or corrupt journal, or a file with a line that is no variable, stops outbound requests until repaired so forgotten values are not silently exposed. `/retry` sends what waited.

approvals display the frozen, shell-quoted command and its reason. what is displayed is what runs: changing a variable while a request of the assistant waits puts the request to you again with the new value.

if the model uses a configured name such as `SERVICE_HOST` as a bare shell word in a suggested command, response validation requests a correction to `wraith::SERVICE_HOST`, with the same three-retry limit. a request to run such a command is refused with that reason. ordinary prose, source-code examples and existing shell expansions are not rewritten. a suggestion remains a suggestion; variable repair does not authorize execution.
