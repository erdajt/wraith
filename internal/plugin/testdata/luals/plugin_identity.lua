---@type string|nil
local identity = wraith.plugins.identity("example")
if identity then
	print(identity == wraith.plugins.identity("example"))
end
print(wraith.capabilities.plugins_identity)
