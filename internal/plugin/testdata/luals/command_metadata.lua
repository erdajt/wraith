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

if wraith.capabilities.command_execution and wraith.capabilities.command_replay then
	wraith.commands.create("load.review", function(ctx)
		local definition = wraith.commands.get("review")
		if definition and definition.kind == "plugin" then
			wraith.commands.run(definition.name, { argument = ctx.argument, bang = definition.bang })
		end
		wraith.commands.create("load.review", function(current)
			assert(current.command).origin = "replay"
		end, "loaded review", { replace = true })
		wraith.commands.replay("load.review", ctx)
	end)
end
