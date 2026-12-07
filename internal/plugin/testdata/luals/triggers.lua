local manager = require("shroud")

manager.setup({
	{
		name = "events",
		dir = "/tmp/events",
		event = function(spec, events)
			print(spec.name, spec.lazy)
			events[#events + 1] = "session_changed"
			return false
		end,
		keys = function(spec, keys)
			print(spec.event[1])
			keys[#keys + 1] = { "x", "command.help", mode = { "n", "v" } }
			return keys
		end,
	},
	{ name = "events", event = false, keys = false },
	{ name = "events", event = "ready", keys = "x" },
	{
		name = "events",
		keys = { "x", { "y", false }, { "z", mode = "chat.normal" } },
	},
	{
		name = "events",
		event = function()
			return { "ready", "session_changed" }
		end,
		keys = function(_, keys)
			keys[1] = { "x", mode = "n" }
		end,
	},
})
