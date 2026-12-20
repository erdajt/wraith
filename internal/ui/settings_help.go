package ui

import (
	"strings"

	tea "github.com/charmbracelet/bubbletea"
)

var settingDescriptions = map[string]string{
	"keymaps":                        "Mode-specific key sequences in vim notation. Each entry has mode, keys, action and optional description. Custom entries override built-in mappings with the same sequence. Use /keymaps to inspect effective mappings. Bind noop to consume a key. Invalid action names or notation leave the previous configuration active.",
	"key_timeout":                    "Milliseconds to wait for a longer mapped sequence, from 50 to 5000. Default 750. An exact match with longer children runs when the timer expires. Incomplete prefixes return once to the original editor. Escape cancels, and changing focus or reloading discards pending input.",
	"environment.scope":              "Default storage for private variable assignments and /env edits. Conversation keeps bindings with the saved conversation, including resume. Directory shares them across chats launched in the same directory. Global keeps them across all chats and directories and warns before changes. Existing bindings are not moved. Active precedence is global, then directory, then conversation. Use /env conversation, /env directory or /env global to manage a specific scope. New chats and forks start with no conversation bindings; inherited bindings remain. Existing scratch shells retain their environment until restarted.",
	"provider":                       "Choose Ollama, an API backend or an installed CLI. Selecting a provider opens its model catalog unless a default model is configured. The conversation remains available, and subsequent requests use the selected backend. API providers receive the context you send; credentials are configured per profile.",
	"providers":                      "Named backend profiles in config.yaml. Configure kind, base_url, key_env or api_key, headers, model catalogs, cli command, thinking capabilities, extra request options and system_prompt. Environment credentials take precedence over inline API keys for HTTP providers. CLI profiles reuse the installed tool login unless explicit credentials are configured. Profile secrets are hidden from settings lists.",
	"execution.auto_share":           "Whether the assistant is given, without a step of yours, a file it asks a tool to read and the output of a command run in blocks mode. mode, the default, shares in auto mode and asks in manual and blocks mode. on and off are your own word and hold in every mode. A command you approve outside blocks mode returns its output either way, unless you hide it. Only on sends changed shell snapshots with a request; otherwise share them with output_share (ctrl+g).",
	"clipboard":                      "Executable and arguments used to copy selected text to the system clipboard. Default [wl-copy] targets Wayland; X11 users can use [xclip, -selection, clipboard]. An empty array disables system copying. Text is also stored in the Wraith prompt register, so normal-mode p still works when the external helper fails.",
	"model":                          "The Ollama model used for new chats. The picker lists installed models. Selecting one saves the default, keeps the current conversation, resets thinking to auto, and loads the model immediately. Wraith does not download missing weights.",
	"thinking":                       "Native model reasoning control. Auto leaves the model default intact. On/off are available for boolean thinking models; low/medium/high appear only when advertised by the model. Thinking consumes output tokens. This controls generation, not whether reasoning is visible.",
	"context":                        "Context capacity for the selected provider and model. Enter any positive integer, including 1000000, or auto to remove this model's override. Ctrl+U clears the field; Escape enters Vim normal mode, then Escape again cancels. Without a value the model's own capacity is used. A local model is given the largest context that still fits on the graphics card, found once and remembered. The limit includes instructions, pins, conversation and reserved output. Changing it updates budgeting and reloads local models. Provider limits and available memory still apply.",
	"reply_limit":                    "Most tokens one reply may take, thinking included. Zero, the default, sets no limit: a reply may take all the context has left, and one that fills it is continued after a compaction. A positive count ends a reply there, and the reply may be incomplete.",
	"threads":                        "CPU inference threads, from 0 to 512. Zero uses Ollama's default. This does not reserve GPU resources. Changing it reloads the model. Start with a modest count if other desktop work needs CPU time.",
	"auto_start":                     "When enabled, start ollama serve if a plain HTTP loopback connection is refused. Existing servers are reused. Remote servers, permission errors and other connection failures do not trigger startup. Logs go to the cache directory as ollama.log. The shared server remains running after Wraith exits.",
	"execution.mode":                 "Manual mode lets the assistant work through a task: it requests each command, you approve it, it runs as a tracked job and the result returns to the assistant. Hide output overrides sharing for that job. Keep chatting while jobs run; use /jobs for live output. Denial stops that turn. In blocks mode nothing opens by itself: a command, a read or a change the assistant asks for waits as a row of the conversation until you press enter on it or run /pending, and command output is shared only on request or when auto_share says so. In manual and blocks mode a file the assistant asks to read is a step you approve too. Auto mode is manual with a check in front of each approval: a separate model call that sees only your messages and the request lets what stays inside your task run unasked, and everything else opens the approval with its reason. /mode dangerous runs without approvals until you quit and is never saved.",
	"execution.file_history_bytes":   "Maximum private file history per conversation root, from 1 to 33554432 bytes. Default 16 MiB. New captures prune only complete unpinned groups; an active or recoverable change is never silently discarded. Accepted operations retain their original limit.",
	"execution.file_history_records": "Maximum captured file records per conversation root, from 1 to 512. Default 128. A multi-file command reserves all its named outputs together. Lower limits apply to new reservations and cannot remove pinned recovery data.",
	"execution.capture_bytes":        "Maximum retained output prefix per job, from 65536 to 268435456 bytes. Default 8 MiB. Further output is drained without blocking and a separate recent tail remains available. Changes apply to new jobs.",
	"execution.tail_bytes":           "Recent output retained even after the prefix is full, from 4096 to 1048576 bytes and at most capture_bytes. Default 64 KiB. History records byte and line offsets so searches preserve source line numbers.",
	"execution.max_jobs":             "Maximum simultaneous tracked commands, from 1 to 32. Default 4. Lowering the limit prevents new launches until capacity is available; already approved jobs continue.",
	"execution.max_reads":            "Maximum calls per model turn to tools that are answered in place, such as the tools that read a file, keep the task list or read and stop a job, from 1 to 1000. Default 150. A call past the budget is not made and ends the turn. A new prompt or a job notification starts a fresh budget.",
	"execution.command_timeout":      "Positive Go duration for each tracked shell job, independent of the model request timeout. Default 10m. Applies to foreground and background jobs. Timeout terminates the process group and preserves captured output.",
	"execution.foreground_wait":      "Positive Go duration an agent turn waits for a command it did not ask to run in the background. Default 2m. A command still running after the wait moves to the background: the model gets a receipt, continues, and is notified when it finishes. The job itself is not stopped.",
	"execution.max_steps":            "Maximum model commands and tool calls in one user turn in auto and dangerous mode, from 1 to 1000. The default is 150. Once the limit is reached, send a new prompt to continue. Manual mode has no such limit: you approve every request there. Commands you run yourself from a block do not count.",
	"execution.output_context":       "Maximum command output bytes considered for the model, from 256 to 65536. The actual excerpt is also capped to the context window. The configured prefix and recent tail remain in /history. Large lines may be omitted from model pages so reads can advance. Raising this value can leave less room for conversation.",
	"compact.mode":                   "Ask prompts at the configured threshold. A decline postpones the prompt until the next qualifying response; the third decline compacts. Auto compacts without prompting. Manual disables threshold compaction. Oversized input still requires compaction, trimming or a larger context before it can be sent.",
	"compact.threshold":              "Estimated context fraction that triggers compaction, from 0.5 to 0.95. Default 0.9 means 90 percent. Output reservations can require compaction earlier. The estimate is conservative and calibrated against Ollama's measured prompt usage.",
	"compact.keep_turns":             "Recent user/assistant pairs retained verbatim during compaction, from 1 to 20. Default 2. Older turns are extracted and independently audited. More retained turns consume more active context and can prevent a useful reduction.",
	"compact.budget":                 "Output-token budget for each extraction and audit request. At least 256. The extraction input and output must fit the context. Default 1536. Too small a budget can truncate extraction; truncated or invalid output never replaces the original chat. Immutable archives preserve the exact source.",
	"theme":                          "Select a built-in or custom named palette. Changes apply across the workspace immediately. Shells can inherit the host terminal colors or use this palette. Custom palettes live in the themes section of config.yaml.",
	"themes":                         "A map of custom palette names. Each requires bg, fg, muted, accent, second, border and warn as quoted #rrggbb strings. A custom name appears in /theme; using an existing name overrides its palette. Theme colors do not change terminal fonts or alpha opacity.",
	"appearance.preview_lines":       "Lines shown beneath each generating request, from 0 to 20. Zero keeps only its header. Enter opens the full received text in the internal viewer.",
	"appearance.background":          "Theme paints the app with its palette background. Inherit emits the host terminal's default background, allowing its configured transparency to show the wallpaper. Wraith cannot set an independent alpha percentage; change opacity and blur in your terminal app. Pane backgrounds have their own terminal.background setting.",
	"appearance.thinking":            "Default visibility of model reasoning. Each thinking section can also be expanded or collapsed with the thinking toggle key or a click. /thinking toggles all sections. Models must actually return thinking text for it to appear.",
	"appearance.mouse_scroll_lines":  "Conversation rows moved per wheel step, from 1 to 20. The pane under the pointer scrolls without changing input focus.",
	"appearance.mouse":               "Enable pane scrolling and clicks on messages, previews and waiting requests. Native row actions open on release. Disable to avoid app mouse capture. Your terminal may allow text selection while holding Shift. Mouse settings do not change normal-mode keyboard navigation.",
	"escape_cancels":                 "Escape pressed twice in normal mode, within the key timeout, ends the reply being written and stops every agent, as /cancel does. On by default.",
	"titles":                         "Ask the conversation's model for a short title once a reply has ended and nothing more is asked of it. Off keeps your first words as the title. Each request is a model call of its own.",
	"tips":                           "Draw key tips: the row of keys above the prompt, the keys beside a title, a status or a list, and the command named on a block. Off by default; with it off wraith draws no tip of its own, and /help still lists every key. An extension shows its own keys unless its hints option is off or set to follow this.",
	"animations":                     "Animate activity indicators at ten frames per second. Disabling reduces the idle redraw cadence to once per second. Responses and shell output still update when new data arrives.",
	"terminal.overlay_width":         "Centered scratch shell width as a fraction of terminal columns, from 0.3 to 0.95. Default 0.7. Read each time the shell is shown. Physical terminal dimensions still impose minimum sizes.",
	"terminal.overlay_height":        "Centered scratch shell height as a fraction of terminal rows, from 0.3 to 0.95. Default 0.6. Read each time the shell is shown.",
	"terminal.split_width":           "Right shell width as a fraction of terminal columns, from 0.25 to 0.7. Default 0.4. The side shell fills the height below the header and above the status/shortcut bars. The prompt and conversation use the remaining width.",
	"terminal.background":            "Inherit uses the terminal default background and clears app content beneath the pane. Theme uses Wraith's palette. A quoted #rrggbb chooses an explicit color. Wallpaper visibility depends on the host terminal's opacity settings.",
	"terminal.foreground":            "Inherit uses the host terminal's default text color. Theme uses the app foreground. A quoted #rrggbb sets an explicit foreground. Applications inside the shell can still emit their own colors.",
	"terminal.scrollback":            "Retained scrollback lines per shell, from 0 to 100000. Default 5000. Shift+PageUp and Shift+PageDown scroll it. Changes apply to newly started shells; /terminal-restart scratch or side starts one again.",
	"terminal.directory":             "Initial directory for new shells and tracked command jobs. Empty uses the directory where Wraith launched. A ~/ prefix expands to your home. Existing interactive shells keep their current directory until restarted. Tracked jobs always start fresh here.",
	"shell":                          "Executable and arguments for interactive terminal panes, for example [zsh, -i]. Tracked jobs use the same executable with -c and do not share pane variables or directory changes. Shell changes apply to newly started panes. Use the interactive panes for programs requiring a TTY.",
	"leader":                         "Normal-mode prefix key for the command hint menu. Default space; any single character can be used. It is ignored in insert mode and shell input. Press the leader, then the displayed one-key or multi-key sequence. Escape closes the menu.",
	"bindings":                       "Map leader sequences to commands without a leading slash, for example b: blocks or 'c c': compact. Spaces separate sequence keys. An explicit map replaces the defaults. Prefix conflicts are rejected. Slash is reserved for searching the menu.",
	"keys":                           "Direct action bindings, including send, editor, focus, cancel, quit, the shell keys the rift package reads, pin_edit, pin_remove, thinking_toggle and setting_help. Global actions must have distinct keys. Pin and setting keys apply only in their picker; thinking_toggle applies in the transcript. preview_reject stops an unfinished response from its fullscreen preview; preview_revise stops it and focuses the draft for new instructions; plain keys apply only outside searches, commands and pending motions. Choose keys your terminal forwards.",
	"editor":                         "Executable and arguments for the external editor, default [nvim]. The file path is appended as a literal argument. Save and exit applies changes; quitting without saving discards them. Invalid saved edits remain on disk with a recovery path. This does not depend on the EDITOR environment variable.",
	"edit":                           "Open the full config.yaml in your configured editor. Save and exit to validate and apply it. Invalid settings do not replace the active configuration; the temporary file remains available for correction.",

	"appearance.activity_shine":   "Sweep a foreground highlight over active response and activity text. Animations must also be enabled.",
	"appearance.response_status":  "Show the current activity beside the assistant heading. Animations controls butterfly motion and dots.",
	"appearance.latest_user":      "Show the latest sent user message below the header while the assistant works. A plugin context region controls its own display.",
	"appearance.user_highlight":   "Shade sent user-message bodies with the theme user_bg color.",
	"appearance.mouse_auto_copy":  "Copy a mouse selection on release; when off, press y to copy it.",
	"appearance.header_model":     "Native header model: auto uses remaining room, show reserves model space, hide leaves it out. A full header region owns its own contents.",
	"appearance.prompt_border":    "Draw full-width top and bottom borders around the prompt above the statusline, with open sides. Turning this off removes the borders while keeping the same input placement.",
	"appearance.prompt_max_lines": "Maximum editable prompt rows, from 1 to 100, excluding the frame. Zero grows up to one third of the terminal height. The conversation always keeps at least five rows. Click an overflow arrow to show the top or bottom without moving your cursor.",
}

// settingHelp opens help for the selected setting and retains the menu for return navigation.
func (a *App) settingHelp(k tea.KeyMsg) bool {
	m := a.popup
	if m.Searching || (m.Kind != "settings" && m.Kind != "value") || k.String() != a.Config.Keys["setting_help"] {
		return false
	}
	if m.Index < 0 || m.Index >= len(m.Items) {
		return true
	}
	key := m.Items[m.Index].Value
	key, _, _ = strings.Cut(key, "=")
	description := settingDescriptions[key]
	if strings.HasPrefix(key, "category.") {
		description = "Open this category to choose a setting. Press " + a.Config.Keys["setting_help"] + " on any setting to read its purpose, limits and behavior. Use j/k or arrows to move, Enter to select, and / to search."
	}
	if description == "" {
		description = "Edit this value in config.yaml. Changes are validated before being applied."
	}
	a.helpReturn = m
	a.showText("setting-help", key, description+"\n\nUse / to search this explanation; j/k or arrows to scroll.")
	a.popup.Hints = "esc returns"
	return true
}
