if wraith.capabilities.detached_scheduling then
	wraith.schedule(function(ctx)
		wraith.notify("shared work in " .. ctx.session.directory)
	end, { detached = true })

	wraith.schedule(function(ctx)
		if ctx.invocation then
			wraith.invocation.finish(ctx.invocation.id, { done = true })
		end
	end, { detached = false })
end
