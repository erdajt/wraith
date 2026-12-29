# providers

`/provider` chooses a configured backend. selecting a profile opens its model catalog unless it has a saved default. `/model` opens the active provider's model picker; `/model exact-model-id` selects an id directly. a session records its provider and model, including when resumed.

| kind | transport | model discovery |
| --- | --- | --- |
| `plugin` | registered lua callbacks and streamed invocation replies | extension-defined model catalog |
| `ollama` | native streaming chat | installed models from `/api/tags` |
| `openai` | openai-compatible chat completions and sse | `/models`, or configured ids |
| `anthropic` | messages api through anthropic's own go sdk, streamed | the sdk's model list, or configured ids |
| `chatgpt` | responses api through openai's own go sdk, streamed, on the chatgpt plan you sign in with | the account's own model list, or configured ids |
| `codex-cli` | installed codex through its app server, streamed; `codex exec` when it has none | native cached catalog, then app-server `model/list`; configurable ids |
| `claude-cli` | installed `claude -p` with streaming json | configured ids, or the list the cli itself gives |

built-in profiles are `ollama`, `openai`, `anthropic`, `chatgpt`, `deepseek`, `codex` and `claude`. add any number of named compatible endpoints. model availability and thinking capabilities vary by account and model; configured catalogs are explicit ids, not a claim that the service grants access.

## signing in to anthropic

the `anthropic` profile talks to the api through anthropic's own go sdk, with real turns, wraith's instructions and its tools. it needs no key in wraith's configuration: where the profile holds or names none, the sdk finds the credential itself, in this order: `ANTHROPIC_API_KEY`, `ANTHROPIC_AUTH_TOKEN`, then the console sign-in on this machine.

```sh
ant auth login        # once, in a terminal of your own; opens the console in a browser
wraith --provider anthropic --model claude-opus-5-5
```

`ant` is anthropic's cli (`go install github.com/anthropics/anthropic-cli/v2/cmd/ant@latest`, or `brew install anthropics/tap/ant`). the sign-in is a console account, separate from a claude.ai plan and billed to the console organization you pick; the sdk keeps its token fresh, and `ant auth logout` removes it. the sdk refuses sign-in files with permissions that are too open; `chmod 600` on the file wraith names repairs that. a key works as before: `key_env` or `api_key` on the profile win over everything the sdk would find. `base_url` names the api with or without its `/v1`.

a claude.ai subscription is used through the `claude` profile, which runs the unmodified `claude` program you signed in to: anthropic allows a subscription in its own applications only, so wraith does not sign in to claude.ai itself.

## signing in with chatgpt

the `chatgpt` profile spends your chatgpt plan instead of api credit, the way openai documents for open source apps ([sign in with chatgpt](https://developers.openai.com/siwc/token-sharing-open-source)): wraith talks to `api.openai.com/v1/responses` through openai's own go sdk, with real turns, its own instructions and its own tools. no codex or other program sits in between.

```
/login chatgpt        opens the browser; agree there, and the profile is signed in
/provider chatgpt     choose one of the models your account lists
/logout chatgpt       ends the session at openai and forgets the tokens here
```

`/login` alone signs in the profile in use, or the first `chatgpt` profile there is. the browser answers to `127.0.0.1` on this machine; where no browser opens, the address is shown and put on the clipboard. on the first sign-in openai registers a client for you and names it after wraith, and you can rename it there. what wraith may use of the plan is yours to see and limit at <https://chatgpt.com/settings/usage>; a plus plan's five-hour limit is shared with every other app that uses it.

the sign-in is kept in `~/.local/share/wraith/chatgpt/`, one file per profile that only you can read, and is renewed by itself. a second account takes a second profile of `kind: chatgpt`. the route keeps nothing at openai between requests (`store: false`), takes no output or temperature limit, and offers wraith's tools in one namespace when `action_protocol: native` is set; without it the profile uses wraith's text requests like any other api profile. a refusal is shown with openai's own code for it, such as a plan limit that is reached.

an api key still works through the `openai` profile, and the `codex` profile still runs the codex program with its own sign-in.

## api profiles

edit `~/.config/wraith/config.yaml` through `/settings` → model → providers, or with your editor:

```yaml
provider: openai
model: your-model-id
providers:
  openai:
    kind: openai
    base_url: https://api.openai.com/v1
    key_env: OPENAI_API_KEY
    model: your-model-id
    token_field: max_completion_tokens
  private-server:
    kind: openai
    base_url: http://127.0.0.1:8000/v1
    models: [your-local-model]
    token_field: max_tokens
    system_prompt: prefer concise reproducible checks
```

set the named environment variable before launching wraith. `api_key` can hold a key directly in the private config file; HTTP profiles prefer a nonempty environment value over an inline key. `headers` supports provider-specific headers. credentials are not shown in settings summaries or copied into conversation context. protect exports and config backups yourself; compression is not encryption.

`extra` adds endpoint-specific request fields, such as temperature or supported reasoning settings. it cannot replace model, messages, system, streaming or tool-control fields. `token_field` chooses `max_tokens` or `max_completion_tokens` for compatible endpoints. the app's context capacity governs local budgeting; cloud APIs enforce their own model limits and do not receive ollama's `num_ctx` option.

`thinking` lists supported picker values for a profile. `thinking_mode` can be `reasoning_effort`, `thinking`, or `adaptive` where the backend supports it. do not list values unsupported by the selected model. an empty list leaves `auto` available. ollama discovers these values from the model instead. codex discovers its reasoning values from native catalog metadata when no explicit thinking list is configured.

`system_prompt` adds provider-specific instructions to ordinary chat requests. compaction uses its dedicated extraction and audit instructions without this chat prompt. global user preferences remain in `instructions.md`.

```sh
wraith --provider openai --model your-model-id
wraith --provider codex
```

## action transport

`providers.<name>.action_protocol` accepts `auto`, `native` or `text`; an omitted value means `auto`.

- `auto` uses native function calls for ollama and plugin models that advertise tools. other providers keep the text request protocol.
- `native` enables function calls for ollama, openai-compatible, anthropic, chatgpt or plugin providers. select a model that supports tools; unsupported endpoints report their error without a silent fallback.
- `text` uses the existing fenced request protocol. cli providers always use this transport and reject `native`.

both transports use the same approval window. manual, auto and dangerous modes offer command requests and the tools extensions register, among them the ones that read and stop a job. the check auto mode makes is a request of its own and offers no tools. blocks mode offers command requests only. compaction and structured extraction requests offer no tools. tool schemas count toward the request budget.

native arguments stay private to the decoder until a completed response passes validation. mixed text/native requests and malformed arguments are rejected.

in manual, auto and dangerous mode one answer may make up to eight native calls. the first is the answer's request; each of the others becomes an answer of its own once the one before it has its result, in the order the model made them, and no model call is spent in between. each goes through the same approval, check and step limit as any request. a decline, a stopped turn, a new prompt from you or a used-up step limit drops the ones that have not started, and the conversation says how many. a command asked for with `background` returns its receipt at once, so the next request follows without waiting for it. blocks mode and the text protocol stay at one request per answer. corrective retries are visible and stop after three attempts. each tells the model what was wrong by name, never by value: the argument a tool does not take, the required one that is missing, the one of the wrong kind and the ones the tool does take, or the field a request does not have. one closing brace too many after a complete request object is taken as the slip it is; more than one, or text after the object, is rejected and said. a text request written with a slip in its fence is taken as the request it names and costs no second answer: a tool object in a `wraith-run` block or a command object in a `wraith-tool` block, the marker on a line of its own above a `json` fence, and an answer that ends with the request object (its command and reason, or its tool) in a plain or `json` fence. a command with a placeholder stays an example, and an object in the middle of an answer or outside a fence is still asked about. every request goes through the same approval as before. network and authentication failures are not retried as protocol corrections.

a conversation is stored the same way under both transports: a call is the request block it amounts to, and what wraith answered follows it. on the native transport of ollama, openai-compatible providers and anthropic, a later request sends each answered call back as the function call it was, with wraith's answer as the tool's result, so the model reads its own history in the form it is asked to write. this holds for calls made as text earlier in the conversation too, on another provider for example, when the function is offered now. a request wraith never answered, an example inside another block and a function no longer offered stay text. anthropic takes them as `tool_use` and `tool_result` blocks, without the thinking of the earlier turn, which its api allows. a provider extension reads them as calls when it registers with `calls = true`, and the stored text otherwise. an extension's request hook that rewrites the messages leaves wraith's plain answers as text as well.

a conversation keeps calls as ordinary text, and job receipts/results return as user evidence. provider call ids and signed thinking blocks are not replayed. wraith's durable job ids remain valid across compaction and resume. historical calls never execute on resume.

## cli profiles

install and authenticate the CLI separately. the default profiles reuse its saved login. `command` is an executable-and-arguments array, allowing an absolute path or your own wrapper. `/model` opens the codex catalog and supports `j`/`k`, arrows, filtering and enter. choosing a model saves it as that provider's default and refreshes its context and thinking settings. `/model exact-model-id` also selects directly.

a codex turn runs on the app server of the installed codex (`codex app-server`), one short-lived process per request. wraith's instructions are given as the thread's base instructions, so they replace codex's own instead of sitting under them; the earlier conversation is given as the user and assistant messages it is made of, and the last message opens the turn. the reply arrives word by word, and so does the reasoning when the model shares a summary. the thread is ephemeral, read-only and never asks for approval, with every feature that gives codex a tool or a connector of its own switched off: wraith asks the installed codex which of the shell, apps, plugins, browser and computer use, image generation, agents, goals and hooks it has (`codex features list`) and turns those off, along with web search and the connectors of your own codex configuration. the model is told that codex's read-only sandbox describes those tools and not what your workspace runs. if codex still reaches for a tool of its own, wraith stops that turn, tells the model what it has here and lets the reply carry on; only a third attempt in one reply ends it with an error that names the tool. a codex without an app server answers through `codex exec`, which delivers whole messages.

a claude turn runs `claude -p` with streaming json and partial messages, so text arrives word by word. wraith passes `--settings '{"showThinkingSummaries":true}'`: without it the newer models think and the stream carries empty thinking pieces.

codex discovery reads `$CODEX_HOME/models_cache.json`, or `~/.codex/models_cache.json`. hidden models are excluded. when the cache is absent or unusable, wraith starts the native app server for a bounded `model/list` request; it does not start a conversation or generation. cached entries reflect the last codex catalog refresh and do not guarantee current account access. run codex itself to refresh stale metadata.

an explicit nonempty `models` list replaces discovery. an old codex list containing only `default` now enables discovery; `default` remains available through `/model default`, where it omits the model flag. a claude list that is empty or contains only `default` is asked of the cli: wraith starts it once without a prompt and reads the models its own picker offers, each with the effort levels it takes. when the cli cannot be asked the list is `default`, `fable`, `opus`, `sonnet` and `haiku`, which the cli resolves to its current models, with `low`, `medium`, `high`, `xhigh` and `max`. any other id still works through `/model <id>`. the Anthropic API and compatible APIs list what their `/models` endpoint returns, with each model's capacity and, for Anthropic, its effort levels; choosing a level there asks for adaptive thinking with its text. custom codex wrappers need the app-server protocol for discovery without a cache; otherwise configure their model list.

wraith launches an isolated, noninteractive child for each request, sends the active conversation through stdin and reads structured response events. it does not attach to another interactive terminal or import an unrelated CLI conversation. wraith owns session persistence and compaction, so archived turns do not silently return through an independent CLI history.

codex uses an ephemeral, read-only invocation with shell tools disabled and without user config. claude uses safe mode with built-in and MCP tools disabled. both start in a temporary directory that is new for every request and removed after it, and wraith supplies its system instructions. the CLI tells its model that directory as its own, so wraith says in the request that it is scratch space and names where you work; a reply that names the scratch directory all the same is given your directory in its place before it is shown, kept or acted on, so such a path never reaches a command or an agent. neither CLI is started in your directory, so nothing of it reaches the provider by the CLI's own means: no instruction file, project configuration or repository metadata. the request says that the directory the CLI reports is scratch space and names the directory your commands run in, with your private values redacted as everywhere else. approved commands always run in the workspace directory, which each result names. this keeps command execution in wraith's approval flow; it is not a replacement for the native CLI's full agent interface. custom wrappers must preserve the expected event format and these execution boundaries.

streamed text and exposed reasoning appear in the same conversation UI as ollama. private reasoning that a provider does not return cannot be displayed. cancellation terminates the child process group. CLI flags evolve; unsupported versions report errors rather than falling back to unstructured terminal scraping.

## protocol references

- [openai chat completions](https://developers.openai.com/api/reference/resources/chat/subresources/completions/methods/create)
- [anthropic message streaming](https://platform.claude.com/docs/en/build-with-claude/streaming)
- [deepseek chat completions](https://api-docs.deepseek.com/api/create-chat-completion/)
- [codex noninteractive mode](https://learn.chatgpt.com/docs/non-interactive-mode)
- [codex configuration](https://learn.chatgpt.com/docs/config-file/config-reference)
- [claude code programmatic usage](https://code.claude.com/docs/en/headless)
- [claude code cli options](https://code.claude.com/docs/en/cli-reference)

for compatible APIs, `reasoning_effort` mode maps `off` to `none` and `on` to `medium`; explicit strings pass through. `thinking` mode sends an enabled/disabled object and includes `reasoning_effort` when a graded value is selected. advertise only values supported by the selected model. [deepseek thinking configuration](https://api-docs.deepseek.com/guides/thinking_mode/)

## profile reference

| field | purpose |
| --- | --- |
| `kind` | `ollama`, `openai`, `anthropic`, `chatgpt`, `codex-cli`, `claude-cli` or `plugin` |
| `base_url` | endpoint for http backends; ollama falls back to the root `host` |
| `model` | saved default selected when activating this profile |
| `models` | explicit model ids; a nonempty list replaces discovery |
| `key_env` | process environment variable containing the api key |
| `api_key` | inline key when environment credentials are not used |
| `headers` | extra http headers |
| `command` | executable and arguments for cli profiles |
| `context` | provider budget override; zero uses automatic resolution |
| `model_contexts` | exact model ids mapped to positive capacities |
| `thinking` | supported values offered by the picker |
| `thinking_mode` | backend request mapping for the configured effort |
| `token_field` | compatible-api token budget field |
| `system_prompt` | additional instructions for ordinary chat |
| `extra` | permitted endpoint-specific request fields |

profile names are local labels. for example, two compatible endpoints can use different names with the same `kind: openai`. changing providers preserves the conversation, so the next request sends the retained context to that provider after privacy filtering. changing a model resets thinking to `auto`; its own capacity override is restored if configured.

## thinking and display

`/model` lists the models with the thinking levels each one takes: `j`/`k` move between models, `h`/`l` or the left and right arrows choose the level on the selected row, and enter takes the model and the level together. `/think <value>` sets a level for the model in use, and `/think` alone opens the same list. `auto` leaves the backend default intact. the `appearance.thinking` setting controls visibility, independently of generation effort. `za` or a click expands a returned thinking section. reasoning streams separately from the answer and is saved for local display; it is not replayed as ordinary conversation text.

local startup and model switches run discovery/capability checks and preload the selected ollama model. api and cli profiles check their configured backend without downloading local weights. authenticated provider calls are not exercised by the offline fixture tests.


## lua providers

register `models`, `show` and `chat` callbacks with `wraith.providers.register`, then select a profile with `kind: plugin`. the host keeps model selection, thinking options, context checks, privacy filtering and tool approval in the native workflow. streaming replies use owned invocation ids; cancellation and reload retire them. provider discovery does not call a model generation callback.

[the provider extension guide](lua/extensions.md#custom-providers) covers callback payloads, streamed deltas, errors and saved profile behavior. [request hooks](lua/extensions.md#request-hooks) transform native request data before final validation. trusted plugins can also access files and make independent network requests, so install only code you trust.
