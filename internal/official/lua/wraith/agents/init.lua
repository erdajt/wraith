local M = {}

local agent_description = table.concat({
	"start another conversation to work on a task in the background while you carry on.",
	"a fresh agent knows only what you put in the prompt: state the goal, what you already ruled out,",
	"where to look and what to report back. set fork to true to start it from a copy of this conversation instead,",
	"so the prompt can be a short directive.",
	"you get a receipt now and the agent's report as a notification when it ends; do not wait, poll or predict its result.",
	"the user does not see the report, so relay what matters.",
	"continue an agent with send_message and the conversation id from its report; stop one with task_stop and the job id.",
	"use it for independent work you can run in parallel or that would fill this conversation with detail you do not need.",
	"do the work yourself when it is a few steps or a lookup whose target you already know.",
}, " ")

local message_description = table.concat({
	"send a further prompt to an agent you started, with its conversation intact.",
	"a resting agent resumes and reports again as a notification; a working agent takes the message with its next step.",
}, " ")

local fresh_notice = table.concat({
	"you are an agent started by another conversation to do the task below. the user is not reading this conversation.",
	"do the work directly; you cannot start agents. requests for approval reach the user and name you.",
	"end with a report for the conversation that started you: what you found or did, with the evidence it needs.",
}, " ")

local fork_notice = table.concat({
	"you are now a fork of the conversation above, working in the background on the task below.",
	"the original conversation continues without you and the user is not reading this one.",
	"commands the original started are not yours to wait for.",
	"do the work directly; you cannot start agents. requests for approval reach the user and name you.",
	"end with a report for the conversation that forked you: what you found or did, with the evidence it needs.",
}, " ")

local function label(value)
	local text = tostring(value or ""):gsub("%c", " "):gsub("^%s+", ""):gsub("%s+$", "")

	return text ~= "" and text or nil
end

local function list(ctx)
	wraith.sessions.list({ session = ctx.session.id, limit = 100 }, function(result)
		if not result.data.ok then
			wraith.notify("agents: " .. result.data.error.message)
			return
		end

		local items = {}
		for _, agent in ipairs(result.data.result.page.items) do
			local name = agent.label ~= "" and agent.label or agent.title
			items[#items + 1] = {
				id = agent.id,
				label = name,
				detail = agent.message_count .. " messages · " .. agent.updated .. " · " .. agent.id,
			}
		end

		if #items == 0 then
			wraith.notify("this conversation has started no agents")
			return
		end

		wraith.ui.select(items, { title = "agents · enter opens the conversation" }, function(choice)
			if not choice.data.cancelled then
				wraith.commands.run("resume", { argument = choice.data.item_id })
			end
		end)
	end)
end

local function register(added)
	wraith.tools.register("agent", {
		description = agent_description,
		background = true,
		parameters = {
			type = "object",
			properties = {
				description = { type = "string", maxLength = 40, description = "three to five words naming the task" },
				prompt = { type = "string", description = "the task, complete enough to act on alone" },
				fork = { type = "boolean", description = "start from a copy of this conversation" },
			},
			required = { "description", "prompt" },
			additionalProperties = false,
		},
		run = function(ctx)
			local arguments = ctx.data.arguments
			wraith.conversations.run(ctx.invocation.id, {
				prompt = tostring(arguments.prompt),
				label = label(arguments.description),
				fork = arguments.fork == true,
				notice = arguments.fork == true and fork_notice or fresh_notice,
			})
		end,
	})
	added[#added + 1] = "agent"

	wraith.tools.register("send_message", {
		description = message_description,
		background = true,
		parameters = {
			type = "object",
			properties = {
				to = {
					type = "string",
					pattern = "^[a-f0-9]{24}$",
					description = "conversation id from the agent's report",
				},
				message = { type = "string" },
			},
			required = { "to", "message" },
			additionalProperties = false,
		},
		run = function(ctx)
			local arguments = ctx.data.arguments
			wraith.conversations.run(ctx.invocation.id, {
				prompt = tostring(arguments.message),
				resume = tostring(arguments.to),
			})
		end,
	})
	added[#added + 1] = "send_message"

	wraith.commands.create("agents", list, "list the agents this conversation started")
end

function M.setup(opts)
	opts = opts or {}
	if opts.enabled == false then
		return
	end

	local added = {}
	local ok, reason = pcall(register, added)
	if not ok then
		for _, name in ipairs(added) do
			wraith.tools.unregister(name)
		end

		error("left out, a name it needs is taken: " .. tostring(reason), 0)
	end
end

return M
