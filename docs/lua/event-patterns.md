# event patterns

[plugin events](../plugins.md#events-and-plugin-lifecycle) · [module metadata](modules.md#metadata-and-hooks) · [lua reference](types/wraith.lua)

`wraith.events.matches(pattern, subject)` tests an explicit string against a bounded glob:

```lua
wraith.events.on("review.selected", function(ctx)
  if not wraith.events.matches("scope/{web,api}/*", ctx.match) then
    return
  end
  wraith.notify("selected scope")
end)
```

matching covers the entire subject and is case-sensitive. `*` includes `/`; `?` matches one Unicode code point. the API never extracts a basename, expands environment variables, resolves paths or reads `ctx.match` for you. payloads are not searched. pass the subject explicitly.

## syntax

| pattern | meaning |
| --- | --- |
| `scope/*` | `scope/` followed by any sequence, including empty text and more slashes |
| `item?` | `item` followed by one Unicode code point |
| `[abc]` | one listed character |
| `[a-z]` | one character in the inclusive range |
| `[^a-z]` | one character outside the range |
| `[-a]`, `[a-]` | a class containing literal `-` and `a` |
| `[]a]` | a class containing literal `]` and `a` |
| `{web,api}` | either alternative; braces may nest |
| `web,api` | either whole-pattern alternative |
| `\*` | a literal `*`; backslash quotes the next character |

an empty pattern matches an empty subject. empty alternatives are valid: `{web,}` matches `web` or empty text. escape commas or braces to match them literally. `[!a]` contains `!` and `a`; only a leading `^` negates a class. unmatched groups, invalid ranges and trailing escapes are errors.

inside a class, escape a literal `[`. unescaped `&&` intersection syntax is rejected. a hyphen must separate a complete range, appear first or last, or be escaped. a literal `]` may appear first, after optional `^`, or be escaped; the class still needs its closing bracket.

this is a portable glob grammar for explicit subjects. it shares wildcard and alternative syntax with Neovim autocommand patterns, without filename processing or Vim regexp escapes. regex operators such as `+`, `(` and `$` are literal characters. POSIX classes are unsupported.

## absent subjects and errors

an omitted or nil subject returns false after the pattern is validated. an explicit empty string can match. numbers and other values are rejected instead of converted to strings. malformed patterns still fail when the subject is absent; use `pcall` to handle a configuration error.

patterns allow at most 1024 valid UTF-8 bytes and subjects at most 4096. neither accepts C0 or DEL control characters. brace nesting is limited to 8. the initial branch plus every unescaped comma outside character classes counts toward a limit of 64, including empty and nested alternatives. translated regex source and RE2 instructions each have a 4096 limit, so expansion-heavy inputs may fail earlier than the raw pattern limit.

## asynchronous batches

`wraith.events.match_async(patterns, subject, callback)` compiles and matches outside the Lua VM. pass the callback in the third position, using `nil` for an absent subject:

```lua
wraith.events.match_async({ "scope/web/*", "scope/api/*" }, "scope/web/login", function(ctx)
  if ctx.data.state == "completed" then
    local matches = ctx.data.result.matches
    wraith.notify(matches[1] and "web scope" or "other scope")
  else
    wraith.notify(ctx.data.error or ctx.data.state)
  end
  wraith.resource.release(ctx.resource.id)
end)
```

the returned [resource handle](services.md#resource-lifecycle) has kind `events.match`. successful terminal data contains `result.matches`, a boolean array in input order. duplicate patterns keep their separate result positions. an empty pattern list succeeds with an empty result array. a nil subject produces false for every valid pattern; an empty string follows the normal glob rules. every distinct pattern is compiled before any matching starts. a malformed later pattern fails the whole batch, even with a nil subject. failures return no partial matches.

| limit | value |
| --- | --- |
| pattern list | consecutive array with at most 512 strings |
| total pattern bytes | 64 kib, including duplicate entries |
| each pattern | 1024 valid UTF-8 bytes, with the syntax limits above |
| subject | nil or at most 4096 valid UTF-8 bytes |
| worker deadline | 5 seconds from worker start |

invalid types, sparse or mixed lists, byte limits, invalid UTF-8 and C0 or DEL characters raise synchronously. glob syntax and translated regex limit errors arrive asynchronously in terminal data. the worker checks cancellation and its deadline before and after bounded compile and match calls. a running native regex call cannot be interrupted, so worker exit may follow the deadline or cancellation notification.

work starts only after the host accepts the creating setup or callback's effects. input strings are detached at reservation. owner unload, rejected publication and runtime closure cancel or discard the work. `resource.cancel(id)` requests cancellation; `resource.status(id)` retains its status and terminal result until `resource.release(id)` or owner retirement. cancellation can report `done = false` while the worker finishes its current call. release handles after processing them. the shared limits of 32 reserved or unfinished workers and 128 retained handles apply.

the completion callback receives fresh workspace state. capture the original event subject or payload yourself when later work needs it. matching does not replay events, load packages or retry failed batches. check `wraith.capabilities.event_pattern_matching_async` before using it on older hosts.

## lifecycle

`events.matches` is available during setup, callbacks, teardown, pure hooks and module metadata resolution. it creates no effects, listeners or registrations. invalid patterns are ordinary catchable validation errors; they do not authorize other host operations inside hooks.

`events.match_async` reserves managed work and is unavailable during teardown, pure hooks and module metadata resolution, including through captured function references.

check `wraith.capabilities.event_pattern_matching` on older hosts. `events.matches` does not add pattern descriptors to Shroud or filter an existing subscription automatically. native events still have no inferred subject. explicit event metadata uses the separate `event_match_metadata` capability.
