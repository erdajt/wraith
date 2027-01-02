package ui

import (
	"fmt"
	"strings"
	"testing"
)

// stopping moves a skill in every way there is, and has wraith end at every point of that: what it writes, moves or
// removes fails from there on. or one alone is done and says that it failed, as when its time was up, and the next ones
// work. then it starts again and looks at what is in use.
const stopping = `
local find, folders = require("wraith.skills.find"), require("wraith.skills.folder")
local move, state, web = require("wraith.skills.move"), require("wraith.skills.state"), require("wraith.skills.web")
local real, left, how, ended = {}, nil, nil, false
for _, name in ipairs({ "write", "rename", "remove", "mkdir" }) do
	real[name] = wraith.fs[name]
	wraith.fs[name] = function(...)
		left = left and left - 1
		if left and (left == 0 or left < 0 and how == "always") then
			ended = true
			if how == "once" then real[name](...) end
			error("wraith ended", 0)
		end
		return real[name](...)
	end
end
local place, files
local function at(name) return place.path .. "/" .. name end
local function write(path, data)
	real.mkdir(path:match("^(.*)/"), { parents = true })
	real.write(path, data, { overwrite = true })
end

-- each is what was decided of the skill that is there, which nobody may use unless it is ready, in both files.
local before = {
	marked = function() return { skills = {} }, { off = "waits" } end,
	source = function(hashes)
		return { skills = { pdf = { from = "a/pdf", waits = true, files = hashes } }, states = { pdf = "always" } }, {}
	end,
	off = function() return { states = { pdf = "off" } }, {} end,
	-- other is what was decided of another skill, which took the place of the one that comes back.
	other = function() return { skills = { pdf = { from = "b/pdf", files = { ["SKILL.md"] = "its hash" } } } }, {} end,
	folder = function(hashes)
		return { skills = { pdf = { from = "a/pdf", files = hashes } }, states = { pdf = "name" } }, { off = true }
	end,
	ready = function(hashes) return { skills = { pdf = { from = "b/pdf", files = hashes } }, states = { pdf = "always" } }, {} end,
}
local function put(allow, meanwhile, update)
	return function(after)
		local staging, replaced = folders.staging(place.path, "pdf"), nil
		web.apart(function()
			staging.write({ name = "SKILL.md", data = "---\ndescription: new\n---\nnew" })
			replaced = move.put(place, "pdf", staging, true)
			return true
		end, function(_, problem)
			if problem then return after() end
			if meanwhile then real.write(at("pdf/more.md"), "more") end
			web.apart(function() move.settle({ from = "b/pdf" }, "pdf", { place = place, allow = allow, update = update }, staging.hashes, replaced) end, after)
		end)
	end
end
local function skill() return { name = "pdf", place = place, folder = at("pdf") } end
local moves = {
	{ "allowed", put(true) },
	{ "waiting", put(false) },
	{ "changed", put(true, true) },
	{ "updated", put(true, false, true), "off folder ready" },
	{ "halfread", put(false, false, true), "marked source ready" },
	{ "rename", function(after) move.rename(skill(), "other", true, after) end },
	{ "delete", function(after) move.delete(skill(), true, after) end },
	{ "recover", function(after)
		real.rename(at("pdf"), at(".old-pdf-0000abcd"))
		web.apart(function() find.names(place) end, after)
	end },
}

wraith.commands.create("stop", function(ctx)
	place = find.places(ctx.session.directory)[2]
	local wrong, count, queue = {}, 0, {}
	local way, wanted = ctx.argument:match("(%S+) (%S+)")
	for _, each in ipairs(moves) do
		for what in pairs(before) do
			local fits = not each[3] and what ~= "ready" and (what ~= "other" or wanted == "recover") or each[3] and each[3]:find(what, 1, true)
			if each[1] == wanted and fits then queue[#queue + 1] = { each, what } end
		end
	end
	local function run(index, stop)
		local now = queue[index]
		if not now then return wraith.notify("stopped " .. count .. " times: " .. table.concat(wrong, "; ")) end
		local each, what = now[1], now[2]
		left = nil
		if wraith.fs.stat(place.path, { missing_ok = true }).exists then real.remove(place.path, { recursive = true }) end
		write(at("pdf/SKILL.md"), "---\ndescription: old\n---\nold")
		local own, entry = before[what](find.hashes(at("pdf"), 1000000))
		write(at("skills.json"), wraith.json.encode(own))
		write(wraith.paths.stdpath("data") .. "/skills/skills.json", wraith.json.encode({ skills = { [at("pdf")] = wraith.json.object(entry) } }))

		left, how, ended = stop, way, false
		each[2](function()
			left, count = nil, count + 1
			find.forget()
			for _, name in ipairs(find.names(place)) do
				local found = find.look(place, name, (state.known(ctx.session.directory)))
				local read = (each[1] == "allowed" or each[1] == "updated") and what ~= "off" and what ~= "folder" and found.description == "new"
				read = read or what == "ready" and found.description == "old"
				if not ended and each[1] == "updated" and what == "ready" and found.told ~= "always" then wrong[#wrong + 1] = "its state is gone" end
				if found.state ~= "off" and found.state ~= "waits" and not read then
					wrong[#wrong + 1] = ("%s of %s, %s %d: %s is %s"):format(each[1], what, how, stop, found.description, found.state)
				end
				if each[1] == "waiting" and found.description == "new" and not found.unread then wrong[#wrong + 1] = "a new one is only off" end
				if not ended and (each[1] == "allowed" or each[1] == "updated") and read and found.state ~= "ready" then wrong[#wrong + 1] = "never let go" end
			end
			if not ended and each[1] == "delete" and #find.names(place) > 0 then wrong[#wrong + 1] = "never deleted" end
			wraith.schedule(function() run(ended and index or index + 1, ended and stop + 1 or 1) end)
		end)
	end
	run(1, 1)
end)
`

// TestNothingUnreadIsUsedWhereverWraithEnds while a skill is replaced, updated, renamed, deleted or comes back.
func TestNothingUnreadIsUsedWhereverWraithEnds(t *testing.T) {
	for _, move := range []string{"allowed", "waiting", "changed", "updated", "halfread", "rename", "delete", "recover"} {
		for _, how := range []string{"always", "once"} {
			t.Run(move+" "+how, func(t *testing.T) {
				a, _ := skillsBeside(t, nil, "{}", stopping)
				pressed(t, a, func(p pressing) {
					p.run("stop " + how + " " + move)
					p.wait("the last stop", func() bool { return strings.HasPrefix(a.notice, "stopped ") || strings.Contains(a.notice, "lua") })
					count := 0
					if fmt.Sscanf(p.notice(), "stopped %d times:", &count); count < 12 || !strings.HasSuffix(strings.TrimSpace(p.notice()), "times:") {
						t.Error(p.notice())
					}
				})
			})
		}
	}
}
