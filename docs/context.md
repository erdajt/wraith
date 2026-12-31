# context and compaction

wraith builds each chat request from its general system prompt, what each feature says of itself ([mode instructions](execution.md#mode-instructions)), what packages [add](lua/extensions.md#instructions), such as the list of [skills](skills.md), the instructions of the provider, global user instructions, exact pins, the compacted working state, the fact ledger, and current conversation messages. reasoning returned by the model is stored for display and recovery but is not replayed as conversation content.

`/remember` and `/instructions` apply across chats. `/pin` is for exact details that must remain in this chat's active context: names, constraints, identifiers, paths or decisions. `/context` reports estimates, the last token count measured by ollama and what the instructions of each package take. the `~` marks an estimate, not an exact tokenizer count.

## capacity

`/settings.context` → context edits the active model's capacity. `/set context 32768` does the same directly. changes persist by provider and exact model id, so switching back restores the override. `/set context auto` removes it.

the resolution order is:

1. `providers.<name>.model_contexts.<model-id>` when set.
2. the provider's positive `context` value.
3. for ollama, the global `context` when it is set. it is zero by default, which leaves the capacity to the model; a positive value caps what the model reports.
4. the model's own capacity, as its provider reports it. the Anthropic API and compatible APIs what their model list states, and the claude CLI what it reports with its first reply, which wraith keeps for the next start. an ollama model whose file sets `num_ctx` gets that; any other is loaded with the most it takes, the context length its own metadata states. only when ollama refuses to load that much is it halved, again and again down to 8192, and the size that loaded is kept in `contexts.json` in wraith's cache directory and tried first at the next start; `/context` says what the model itself takes when that is more. a large context on a small graphics card moves part of the model to the processor and makes it slow: `/set context NUMBER` gives that model a smaller one.
5. when the provider says nothing: 8192 for ollama, 200000 for Anthropic or claude CLI, and 128000 for compatible APIs.

the values of step 5 are application budgets, not assertions that every backend model supports them. explicit overrides accept any positive integer and are never clamped to the discovered value. set a provider default or a model override when its service documents a different capacity.

```yaml
providers:
  claude:
    kind: claude-cli
    command: [claude]
    context: 0
    model_contexts:
      your-model-id: 1000000
```

local preloading, requests, the usage meter, shared-output sizing and compaction all use the resolved budget. compatible HTTP APIs and claude CLI enforce their own native limits; this setting controls wraith's budgeting there.

## budgeting

before sending, the app estimates input tokens and keeps room for the reply plus a small margin: the reply limit when one is set, otherwise a quarter of the context and no more than 8192 tokens. it scales estimates upward when ollama's last measured prompt exceeds the corresponding estimate. an oversized request is stopped before transmission and the draft is retained. the app does not discard old messages to make it fit. tokenization is model-specific, so estimates cannot guarantee that the server will never truncate; use a margin and inspect measured counts.

threshold checks happen after complete assistant responses. with `compact.mode=auto`, compaction starts when usage reaches the configured threshold, 90% by default. with `ask`, a popup asks after each response above that threshold. `n`, the no option, or closing that threshold popup counts as a decline. the third decline starts compaction. successful compaction resets the counter.

`manual` disables threshold prompts and automatic compaction. `/compact` remains available. a draft that cannot fit has a separate pre-send compact prompt in ask/manual modes; declining it retains the draft and does not send anything. `compact.mode=auto` tries compaction directly, and so do the auto and dangerous [modes](execution.md#modes) whatever `compact.mode` says: a turn you left to itself is not held up by a full context. the room kept for a reply can require this earlier than the 90% threshold.

every question about compacting has three answers: yes, no, and notes. notes opens a field for what the compaction must keep, in your own words, and compacts with it when you press enter; `esc` from normal mode returns to the question. `/compact` takes the same notes after its name, as in `/compact keep the credentials table and every port that answered`. the notes go to the archivist and to the auditor as a weight on what is kept, at most 2000 characters, and are not stored.

## the length of a reply

`reply_limit` is the most tokens one reply may take, thinking included. it is zero by default, which sets no limit: the request then names what the context has left after the input, so a reply ends where the context does and the provider is never left to drop the start of the conversation to make room. an anthropic model is asked for no more than its own ceiling, as its list states it.

a reply that ran out of room is taken up again. the conversation gets a row that says it was cut, the model is told to continue from where it stopped, and the next call starts as any other does: when the context is full it is compacted first, unasked in the auto and dangerous modes and after your answer in the others, and the reply goes on from the memory and the turns kept. what a cut reply was still asking for is not acted on, since the request may be half written; the model is told to make it again. three replies cut in a row are continued, and the fourth ends the turn with a row that says so.

with a positive `reply_limit` a reply that reaches it ends there, the status line says so, and nothing is continued.

## replacement transaction

1. copy the complete current session into the gzip recovery cache.
2. write a separate immutable gzip archive before requesting any summary.
3. retain the configured recent user/assistant pairs verbatim.
4. divide older messages into bounded, unicode-safe fragments with message, role and part labels.
5. send each fragment with a dedicated extraction prompt requesting structured working state and durable facts. the normal chat instructions and unrelated history are not dumped into this job.
6. send the source fragment and candidate memory through a separate omission audit. append missing facts returned by that audit.
7. preserve prior ledger entries, pins and selected exact literals from the source. keep previous working state in the ledger.
8. reject empty, malformed, truncated, oversized or non-shrinking replacements. otherwise atomically save the candidate session, then replace the in-memory state.

extraction uses native thinking off when supported, otherwise low when supported, otherwise the model default. each extraction and audit has its own output allowance; they share the operation timeout. cancellation or failure keeps the original session active and leaves the archive available. a draft edited during compaction remains a draft for review.

## preservation limits

the full archived transcript is lossless, and pins plus existing ledger strings are retained exactly. model-written summaries and audits cannot prove that every meaningful detail survived. pin critical literals, review the compacted state with `/export`, and use `/archives` whenever the original wording matters.

the audit is a separate request to the selected model, not a different independent model. deterministic literal recovery reads the text of the messages and the values in the arguments of a call. it covers backtick spans, urls, ipv4/port strings, references to private variables, paths and numbered identifiers such as `ABC-123`; it is not a universal parser for every identifier or source language. a path is kept whole, with the line number behind it, as in `internal/ui/settings.go:168`. one that does not start at a root is taken for a path when it starts with `./`, `../` or a variable such as `$HOME`, when a part of it has an ending such as `.go` or is a reference to a private variable, or when a host with its port stands before it, so `pass/fail` and `70/100` give nothing, and neither does a relative path without an ending, such as `internal/ui`. of the lines a search prints around a match only the path is kept.

protected facts are never silently pruned. a large ledger may eventually prevent useful compaction. the app then retains the original and reports the limit. increase context if hardware permits, reduce retained recent turns or start a new chat carrying the pins you choose.

## recovery

`/archives` lists originals for the current chat. selecting one creates a new session id and keeps the archived file unchanged. `/restore filename.json.gz` does the same explicitly. the recovery cache is an additional last-known original; the permanent archive directory retains earlier originals as well.

active sessions, archives and recovery snapshots all contain the session schema in compressed json. inspect a copy with `gzip -dc file.json.gz`. edits to assistant replies also archive the previous session before replacement. failed compaction attempts may leave valid archives that were never referenced by a committed replacement; the archive picker includes them.

## failed compaction

wraith retries a failed model compaction up to three times after the first attempt. each retry receives the validation error and a bounded excerpt of the rejected extraction and audit. it starts from the original conversation, not the failed candidate. cancellation and invalid local budgets stop immediately. exhausting retries leaves the active conversation unchanged; the recovery cache and archive remain available.

protected facts cannot always fit into a smaller context. retries do not relax preservation checks or silently trim them. increase context, reduce recent turns, or start another session if the protected material itself fills the window.

submission checks use the prepared provider request, including native tool schemas and private-variable instructions. capacity failures retain the draft and use the configured compaction flow. privacy or provider-configuration errors stop submission without starting compaction.
