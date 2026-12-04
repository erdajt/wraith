if wraith.capabilities.command_metadata then
	wraith.commands.create("review", function(ctx)
		local command = assert(ctx.command)
		local name = command.name .. ":" .. command.typed_name
		local source = command.origin .. ":" .. command.source_origin
		if command.bang then
			wraith.notify(name .. " " .. source .. " " .. ctx.argument)
		end
	end, "review", { bang = true, arguments = true })
end
