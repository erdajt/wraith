package plugin

import (
	"slices"
	"strings"
	"testing"
)

const managerStartupEarly = `
local startup = require("wraith.manager.startup")
local missing, running, operation, completion = true, false, nil, nil
local starts, order, loaded = 0, {}, {}
local store = {
	status = function()
		return operation
	end,
	inspect = function()
		return {}, {}
	end,
	missing = function()
		return missing and { "app" } or {}
	end,
	busy = function()
		return running
	end,
	plan_missing = function()
		return "plan"
	end,
	execute = function(plan, changed, callback)
		starts, running, completion = starts + 1, true, callback
		operation = { id = "operation:" .. starts, state = "running" }
		order[#order + 1] = "install"
		return operation.id
	end,
}
local loader = {
	refresh = function() end,
	available = function(name)
		return name ~= "app" or not missing
	end,
	identity = function(name)
		return loaded[name] and "loaded" or nil
	end,
	initialize_one = function()
		return false
	end,
	is_loaded = function(name)
		return loaded[name] == true
	end,
	load = function(name)
		assert(name ~= "broken", "its setup raised")
		loaded[name] = true
		order[#order + 1] = name
	end,
}
local controller = startup.new({
	ordered = { { name = "shipped" }, { name = "broken" }, { name = "needs-app" }, { name = "app" } },
	start = { "shipped", "broken", "needs-app", "app" },
	by_name = {
		shipped = { dependencies = {} },
		broken = { dependencies = {} },
		["needs-app"] = { dependencies = { "app" } },
		app = { dependencies = {} },
	},
}, store, loader, function() end, function() end, function(name)
	local ok, reason = pcall(loader.load, name)
	return not ok and tostring(reason) or nil
end, store.execute)
wraith.commands.create("wake", function()
	controller.wake(false)
end)
wraith.commands.create("finish", function()
	running, missing = false, false
	operation.state = "installed"
	completion(operation)
end)
wraith.commands.create("inspect", function(ctx)
	local actual = table.concat(order, ",") .. ":" .. tostring(controller.pending())
	assert(actual == ctx.argument, actual)
end, "inspect", { arguments = true })
`

// TestManagerStartupLoadsWhatIsOnDiskBeforeItInstalls starts a package that is there before one that has to be
// fetched, keeps one that depends on the fetched package for after it, and goes on past a package whose load raises.
func TestManagerStartupLoadsWhatIsOnDiskBeforeItInstalls(t *testing.T) {
	r := openManagerRuntime(t, managerStartupEarly)
	notices := drainManagerEvents(t, r, submitManagerCommand(t, r, "wake", ""))
	if !slices.ContainsFunc(notices, func(notice string) bool { return strings.HasPrefix(notice, "package broken did not load: ") }) {
		t.Fatalf("a package that did not load was not named: %v", notices)
	}
	managerCommand(t, r, "inspect", "shipped,install:true")
	drainManagerEvents(t, r, submitManagerCommand(t, r, "finish", ""))
	managerCommand(t, r, "inspect", "shipped,install,needs-app,app:false")
}
