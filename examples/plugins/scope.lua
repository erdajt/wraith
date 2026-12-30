return {
  setup = function(options)
    assert(type(options.path) == "string", "scope requires a policy file")
    local buffer, window
    local policy, revision = nil, 0
    ---@type string?
    local failure = "policy has not been loaded"

    -- refusal is why a command is outside the policy, or nil.
    local function refusal(command)
      if not policy then return failure end
      if command.directory ~= policy.directory then return "command directory is outside policy" end
      if policy.shell and command.shell ~= policy.shell then return "shell is outside policy" end
      for _, allowed in ipairs(policy.commands) do
        if allowed == command.text then return end
      end
      return "command is not in the exact allowlist"
    end

    -- decide puts the gate in place. added again it sends a call that still waits back to the first gate, so no answer of
    -- an older policy lets it run.
    local function decide()
      pcall(wraith.gates.remove, "scope")
      wraith.gates.add("scope", function(ctx)
        local details = ctx.data.details
        local why = details and details.kind == "command" and refusal(details)
        wraith.invocation.finish(ctx.invocation.id, why and { decision = "deny", text = why } or { decision = "allow" })
      end)
    end

    local function reload()
      policy, failure = nil, "policy is loading"
      decide()
      revision = revision + 1
      local current = revision
      wraith.fs.read_async(options.path, { max_bytes = 65536 }, function(ctx)
        wraith.resource.release(ctx.resource.id)
        if current ~= revision then return end
        if ctx.data.state ~= "completed" then
          failure = ctx.data.error or "policy read failed"
        elseif ctx.data.result.truncated then
          failure = "policy exceeds 65536 bytes"
        else
          local ok, decoded = pcall(wraith.json.decode, ctx.data.result.data)
          local commands = ok and type(decoded) == "table" and decoded.commands or nil
          if not ok or type(decoded) ~= "table" or type(decoded.directory) ~= "string" or type(commands) ~= "table" then
            failure = "policy requires a directory and exact command list"
          else
            local valid = #commands > 0
            for _, command in ipairs(commands) do valid = valid and type(command) == "string" end
            if valid then policy, failure = decoded, nil else failure = "policy command list is invalid" end
          end
        end
        decide()
        wraith.events.emit("scope.loaded", { ready = policy ~= nil, error = failure })
      end)
    end

    wraith.commands.create("scope-reload", reload, "reload the exact command policy")
    wraith.commands.create("scope", function()
      local lines = { "command policy" }
      if policy then
        lines[#lines + 1] = policy.directory
        for _, command in ipairs(policy.commands) do lines[#lines + 1] = command end
      else
        lines[#lines + 1] = failure
      end
      if buffer and pcall(wraith.buffers.get, buffer) then
        wraith.buffers.set_lines(buffer, 0, -1, lines)
      else
        buffer = wraith.buffers.create({ name = "scope", lines = lines })
      end
      if window and pcall(wraith.windows.get, window) then
        wraith.windows.focus(window)
      else
        window = wraith.windows.open(buffer, { position = "right", focus = true, title = "scope" })
      end
    end)
    decide()
    wraith.schedule(reload)
  end,
}
