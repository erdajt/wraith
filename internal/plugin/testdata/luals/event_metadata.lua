local id = wraith.events.on("review.selected", function(ctx)
	if ctx.match ~= nil then
		print(ctx.match:sub(1, 8))
	end
end)

wraith.events.emit("review.selected", { id = "task-1" }, { match = "scope/web" })
wraith.events.emit("review.selected", nil, { match = "" })
wraith.events.dispatch("review.selected", {}, { listeners = { id }, match = "scope/web" })
print(wraith.capabilities.event_match_metadata)
