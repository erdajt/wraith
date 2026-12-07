if wraith.capabilities.command_aliases then
	wraith.commands.create(
		"review.note",
		function(ctx)
			wraith.prompt.set("review " .. ctx.argument)
		end,
		"prepare a review prompt",
		{
			aliases = { "Review", "Tools.Note" },
			arguments = true,
			bang = true,
		}
	)

	wraith.commands.create("review.start", function(ctx)
		local definition = wraith.commands.get("Review")
		if definition and definition.kind == "plugin" then
			local declared = table.concat(assert(definition.aliases), ", ")
			local visible = table.concat(assert(definition.visible_aliases), ", ")
			wraith.notify(definition.name .. ": " .. declared .. " / " .. visible)
			wraith.commands.run("Review", { argument = ctx.argument, bang = true })
		end
	end)
end
