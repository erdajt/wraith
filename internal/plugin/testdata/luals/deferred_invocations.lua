if wraith.capabilities.deferred_invocations then
	wraith.tools.register("deferred_example", {
		description = "resume a request after shared work",
		parameters = { type = "object", properties = {}, additionalProperties = false },
		run = function(ctx)
			local id = assert(ctx.invocation).id
			local handle = wraith.invocation.defer(id, function(current)
				wraith.invocation.finish(assert(current.invocation).id, {
					directory = current.session.directory,
				})
			end, {
				cleanup = function(reason)
					---@type Wraith.InvocationCleanupReason
					local result = reason
					wraith.notify("request stopped: " .. result)
				end,
			})
			wraith.schedule(function()
				---@type boolean
				local queued = wraith.invocation.resume(handle)
				if not queued then
					wraith.notify("request already ended")
				end
			end, { detached = true })
		end,
	})

	wraith.commands.create("cancel_held", function(ctx)
		---@type boolean
		local canceled = wraith.invocation.cancel_deferred(ctx.argument)
		if not canceled then
			wraith.notify("no pending request")
		end
	end)

	wraith.providers.register("deferred_types", {
		models = function(ctx)
			wraith.invocation.defer(assert(ctx.invocation).id, function() end)
		end,
		show = function(ctx)
			wraith.invocation.defer(assert(ctx.invocation).id, function() end, nil)
		end,
		chat = function(ctx)
			wraith.invocation.defer(assert(ctx.invocation).id, function() end, {})
		end,
	})
end
