---@type boolean
local absent = wraith.events.matches("*", nil)
---@type boolean
local empty = wraith.events.matches("*", "")
---@type boolean
local omitted = wraith.events.matches("scope/*")
---@type boolean
local matched = wraith.events.matches("{scope,project}/[a-z]*", "scope/web")
print(absent, empty, omitted, matched, wraith.capabilities.event_pattern_matching)
