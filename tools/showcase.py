"""sample content and keyboard walkthrough for real terminal captures."""

import json
import sys
import time

READINGS = """day,station,rain_mm,wind_kmh
mon,north,12.4,18
mon,harbour,9.1,31
tue,north,0.0,12
tue,harbour,0.0,27
wed,north,21.8,22
wed,harbour,,44
thu,north,3.2,15
thu,harbour,2.7,29
fri,north,7.5,19
fri,harbour,6.9,33
"""

REVIEW = """## a week of rain

**wraith::STATION_HOST** · two stations · five days

| day | north | harbour | remark |
| --- | --- | --- | --- |
| mon | 12.4 mm | 9.1 mm | rain at both |
| tue | 0.0 mm | 0.0 mm | dry |
| wed | 21.8 mm | missing | the wettest day |
| thu | 3.2 mm | 2.7 mm | light |
| fri | 7.5 mm | 6.9 mm | rain at both |

### fetch the missing value

```sh
curl -sS wraith::STATION_URL/harbour.csv \\
  | grep '^wed'
```

this is a **suggested command**. open the block to edit it before running.

- the harbour gauge reported no rain on wednesday, which is not the same as zero
- leave the row empty until the station answers
- the wind was strongest on that day"""

ORDERED = """## the wettest days

wednesday at the north station leads with 21.8 mm, then monday with 12.4 mm. the harbour row without a value sorts first and is not a dry day.

**next:** ask the station for the missing rain before you average the week."""


def provider():
    first = sys.stdin.readline()
    if first.startswith("{") and json.loads(first).get("type") == "control_request":
        models = [{"value": name, "displayName": name, "supportedEffortLevels": ["low", "high"]} for name in ("offline-showcase", "alternate-fixture")]
        print(json.dumps({"type": "control_response", "response": {"subtype": "success", "response": {"models": models}}}), flush=True)
        return
    messages = json.loads((first + sys.stdin.read()).split("Conversation JSON:\n", 1)[1])
    prompt = messages[-1]["content"]
    if "put the readings in order" in prompt:
        answer = "the file is small, so sorting it is enough.\n\n```wraith-tool\n" + json.dumps({"tool": "extension", "name": "request_command", "arguments": {
            "title": "order the readings by rain",
            "command": "sort -t, -k3 -n readings.csv; sleep 15; printf '\\nordered by rain\\n'",
            "reason": "see the wettest days first; nothing is changed"}}) + "\n```"
    elif "read the readings" in prompt:
        answer = REVIEW
    else:
        answer = ORDERED
    thinking = "compare the two stations day by day. an empty value is not a zero, so name it as missing and say how to get it."
    print(json.dumps({"type": "stream_event", "event": {"delta": {"thinking": thinking}}}), flush=True)
    for start in range(0, len(answer), 36):
        print(json.dumps({"type": "stream_event", "event": {"delta": {"text": answer[start:start + 36]}}}), flush=True)
        time.sleep(0.015)
    print(json.dumps({"type": "result"}), flush=True)


def walkthrough(send, command, capture, pump):
    def press(keys):
        for key in keys:
            send(key, 0.12)

    question = "read the readings and tell me what stands out"
    pump(4)
    capture("welcome", "luna over an empty conversation in rose-pine")
    for entry in ("STATION_HOST=weather.example.test # where the readings come from",
                  "STATION_URL=https://weather.example.test/week # one file for each station"):
        command("/env set " + entry)
        send("\x1b")
        send("i")
    command("/pin an empty value means missing, not zero")
    command("/remember answer with a table when there is something to compare")
    command(question)
    pump(1)
    capture("conversation", "a table, a private value filled in on screen and a suggested command")
    press("\x1b\t]za")
    capture("thinking", "expanded thinking and the conversation cursor")
    press("za/station\r")
    capture("search", "highlighted matches with the cursor at one of them")
    press("v2e")
    capture("selection", "character selection in the conversation")
    press("y ")
    capture("leader", "leader sequences for workspace actions")
    press("\x1b\ti")
    command("/blocks")
    capture("blocks", "what can be done with a suggested command")
    send("\x1b")
    send("compare this week with the one before")
    send("\x05", 0.8)
    capture("editor", "neovim editing the prompt")
    send("\x1b:q!\r", 0.7)
    send("\x1b")
    press("ddi")
    command("put the readings in order")
    pump(1)
    capture("approval", "a command, its reason and what you can answer")
    press("j\r")
    send("show the three wettest days only")
    capture("modify", "a change the assistant is asked to make to its command")
    send("\x1b\x1b", 0.8)
    press("j")
    send("\r", 1)
    command("/jobs")
    capture("jobs", "what runs, on the page of the tasks package")
    send("\r")
    send("/north\r")
    capture("output", "the output of a running job with a match")
    send("q")
    pump(16)
    for name, cmd, caption in [
        ("variables", "/env", "private values, which stay on this machine, and what the assistant is told of them"),
        ("pins", "/pins", "an exact fact with its keys"),
        ("models", "/model", "the models of the sample provider"),
        ("providers", "/provider", "local, api and cli profiles"),
        ("settings", "/settings", "settings by category"),
        ("appearance", "/settings.appearance", "how wraith looks"),
        ("context-settings", "/settings.context", "capacity and compaction"),
    ]:
        command(cmd)
        capture(name, caption)
        send("q" if name == "variables" else "\x1b")
    command("/settings.execution")
    send("?")
    capture("setting-help", "what a setting does")
    send("\x1b")
    send("\x1b")
    send("/settings.")
    capture("completion", "completion of the categories")
    send("\x1b")
    press("ddi")
    command("/shroud")
    capture("packages", "the packages that ship with wraith")
    send("q")
    command("/resume")
    capture("sessions", "the conversations of this directory")
    send("\x1b")
    command("/clear")
    command(question)
    pump(1)
    send("\x1bs", 0.6)
    send("printf '\\033[35mREADINGS\\033[0m\\n'; cat readings.csv\r")
    send("\x1c")
    press("\x1b\tgg/station\r")
    capture("workspace", "a conversation with a search beside a shell")
    send("\t")
    for theme in ("phosphor", "rose-pine", "dracula", "everforest", "nord", "catppuccin-mocha", "tokyo", "ember", "ice", "mono"):
        send("i")
        command("/theme " + theme)
        press("\x1b\tgg/station\r")
        capture("theme-" + theme, "the same workspace in " + theme)
        send("\t")
    send("i")
    command("/theme rose-pine")
    send("\x1bs")
    send("\x1be", 0.6)
    send("cat readings.csv\r")
    capture("scratch-shell", "a shell in the middle of the conversation")
    send("\x1b", 0.1)
    send("\x1b", 0.6)
    press("gg/north\rv2e")
    capture("terminal-copy", "search and selection over what a shell printed")
    send("y")
    send("i")
    send("\x1be")
    press("\x1b\tgg\x05")
    capture("fork", "changing an earlier prompt asks for a conversation of its own")
    press("\x1b\ti")
    command("/context")
    capture("context", "what the next request takes")
