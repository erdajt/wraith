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

## lifecycle

matching is available during setup, callbacks, teardown, pure hooks and module metadata resolution. it creates no effects, listeners or registrations. invalid patterns are ordinary catchable validation errors; they do not authorize other host operations inside hooks.

check `wraith.capabilities.event_pattern_matching` on older hosts. `events.matches` does not add pattern descriptors to Shroud or filter an existing subscription automatically. native events still have no inferred subject. explicit event metadata uses the separate `event_match_metadata` capability.
