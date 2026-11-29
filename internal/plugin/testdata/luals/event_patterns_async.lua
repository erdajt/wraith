---@type string
local handle = wraith.events.match_async({ "scope/*", "other" }, "scope/web", function(ctx)
	---@type boolean[]
	local matches = ctx.data.result.matches
	print(matches[1], ctx.resource.id, ctx.data.state)
end)
wraith.events.match_async({}, nil, function(ctx)
	print(#ctx.data.result.matches)
end)
print(wraith.resource.status(handle), wraith.capabilities.event_pattern_matching_async)
wraith.resource.cancel(handle)
wraith.resource.release(handle)
