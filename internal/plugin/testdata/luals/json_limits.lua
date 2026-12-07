---@type Wraith.JSONEncodeLimits
local limits = { max_depth = 16, max_nodes = 4096, max_bytes = 128 * 1024 }
---@type string
local encoded = wraith.json.encode({ value = "snapshot" }, limits)
print(encoded, wraith.json.encode({}, nil), wraith.json.encode({}))
print(wraith.capabilities.json_encode_limits)
