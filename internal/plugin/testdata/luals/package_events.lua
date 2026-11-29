local manager = require("shroud")
manager.setup({
	{
		"owner/history.wraith",
		event = {
			"history.open scope/*",
			{ event = { "history.open", "history.preview" }, pattern = { "local/*", "shared/*" } },
			{ "ready", "session_changed" },
			{ event = "history.empty", pattern = "" },
		},
	},
	{
		"history.wraith",
		event = function(_, events)
			for _, event in ipairs(events) do
				if type(event) == "table" then
					event.pattern = event.pattern .. "*"
				end
			end
			events[#events + 1] = { event = "history.open", pattern = "scope/web" }
			return events
		end,
	},
})
