package main

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/charmbracelet/x/ansi"
	"github.com/erdajt/wraith/internal/config"
	"github.com/erdajt/wraith/internal/config/configtest"
	"github.com/erdajt/wraith/internal/terminal"
)

func TestInteractiveStreamingFilePreview(t *testing.T) {
	interactiveStreamingFilePreview(t, "")
}

func TestInteractiveRejectStreamingFilePreview(t *testing.T) {
	interactiveStreamingFilePreview(t, "reject")
}

func TestInteractiveReviseStreamingFilePreview(t *testing.T) {
	interactiveStreamingFilePreview(t, "revise")
}

func TestInteractiveCommandNotificationApproval(t *testing.T) {
	interactiveStreamingFilePreview(t, "notify")
}

func TestInteractiveMouseSelectionAndScrolling(t *testing.T) {
	interactiveStreamingFilePreview(t, "mouse")
}

func interactiveStreamingFilePreview(t *testing.T, decision string) {
	t.Helper()
	root := t.TempDir()
	t.Setenv("WRAITH_TEST_WORKSPACE", root)
	t.Setenv("TERM", "xterm-256color")
	ctx, cancel := context.WithTimeout(t.Context(), 90*time.Second)
	defer cancel()
	chunks := make(chan string)
	requestDone := make(chan struct{})
	type message struct {
		Role, Content string
		ToolCalls     []json.RawMessage `json:"tool_calls"`
	}
	second := make(chan []message, 1)
	var requests atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost {
			fmt.Fprint(w, `{"data":[{"id":"preview-fixture"}]}`)
			return
		}
		n := requests.Add(1)
		if decision == "revise" && n == 2 {
			var body struct{ Messages []message }
			if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
				http.Error(w, err.Error(), http.StatusBadRequest)
				return
			}
			second <- body.Messages
			w.Header().Set("Content-Type", "text/event-stream")
			fmt.Fprint(w, "data: {\"choices\":[{\"delta\":{\"content\":\"revised answer\"},\"finish_reason\":\"stop\"}]}\n\ndata: [DONE]\n\n")
			return
		}
		if n != 1 {
			http.Error(w, "unexpected continuation", http.StatusConflict)
			return
		}
		defer close(requestDone)
		w.Header().Set("Content-Type", "text/event-stream")
		for {
			select {
			case <-ctx.Done():
				return
			case <-r.Context().Done():
				return
			case chunk := <-chunks:
				if _, err := fmt.Fprintf(w, "data: %s\n\n", chunk); err != nil {
					return
				}
				w.(http.Flusher).Flush()
				if chunk == "[DONE]" {
					return
				}
			}
		}
	}))
	defer func() { cancel(); server.CloseClientConnections(); server.Close() }()
	c := configtest.Themed()
	c.AutoStart, c.Titles, c.Animations, c.Tips = false, false, false, true
	c.Clipboard = nil
	if decision == "mouse" {
		c.Animations = true
		t.Setenv("WRAITH_IMAGES", "0")
		c.Clipboard = []string{"/bin/sh", "-c", `cat > "$1/copied"; printf x >> "$1/copies"`, "copy", root}
	}
	c.Provider, c.Model = "openai", "preview-fixture"
	profile := c.Providers[c.Provider]
	profile.BaseURL, profile.APIKey, profile.KeyEnv = server.URL, "fixture", ""
	profile.Model, profile.Models = c.Model, []string{c.Model}
	c.Providers[c.Provider] = profile
	c.Terminal.Directory = root
	if err := config.Save(root+"/config/config.yaml", c); err != nil {
		t.Fatal(err)
	}
	marker := filepath.Join(root, "invoked")
	lua := fmt.Sprintf(`wraith.tools.register("put", {
	description = "write a file",
	inline = true,
	parameters = { type = "object" },
	preview = { subject = "/path", text = "/content", before = "/before" },
	prepare = function(ctx)
		local marker = assert(io.open(%q, "w"))
		marker:write("invoked")
		marker:close()
		local args = ctx.data.arguments
		wraith.invocation.finish(ctx.invocation.id, { change = { path = args.path, content = args.content } })
	end,
	run = function(ctx) wraith.invocation.finish(ctx.invocation.id, "wrote " .. ctx.data.arguments.path) end,
})
`, marker)
	switch decision {
	case "notify", "mouse":
		lua += `
require("shroud").setup({
	{ "erdajt/approval.wraith", opts = { mode = "blocks" } },
	{ "erdajt/statusline.wraith", opts = { logos = false, latest_prompt = { label = "current: " } } },
})
`
	default:
		lua += `
require("shroud").setup({ { "erdajt/approval.wraith", opts = { mode = "manual" } } })
`
	}
	if err := os.WriteFile(root+"/config/init.lua", []byte(lua), 0600); err != nil {
		t.Fatal(err)
	}
	p, err := terminal.Start([]string{os.Args[0], "-test.run=^TestTUIHelperProcess$"}, root, 100, 30)
	if err != nil {
		t.Fatal(err)
	}
	defer p.Close()
	screen := terminal.NewScreen(100, 30, 100)
	visible := func() string { return ansi.Strip(strings.Join(screen.Lines(false, "", ""), "\n")) }
	send := func(s string) {
		t.Helper()
		if err := p.Write([]byte(s)); err != nil {
			t.Fatal(err)
		}
	}
	waitScreen := func(want string, ready func(string) bool) {
		t.Helper()
		deadline := time.NewTimer(15 * time.Second)
		defer deadline.Stop()
		for !ready(visible()) {
			select {
			case event, ok := <-p.Events:
				if !ok || event.Err != nil {
					t.Fatalf("terminal ended before %q: %v\n%s", want, event.Err, visible())
				}
				if reply := screen.Feed(event.Data); len(reply) > 0 {
					send(string(reply))
				}
			case <-deadline.C:
				t.Fatalf("waiting for %q:\n%s", want, visible())
			case <-ctx.Done():
				t.Fatalf("terminal deadline: %v\n%s", ctx.Err(), visible())
			}
		}
	}
	wait := func(want string) {
		t.Helper()
		waitScreen(want, func(screen string) bool { return strings.Contains(screen, want) })
	}
	stream := func(chunk string) {
		t.Helper()
		select {
		case chunks <- chunk:
		case <-requestDone:
			t.Fatal("stream request ended before the next fragment")
		case <-ctx.Done():
			t.Fatal(ctx.Err())
		}
	}
	leaveInsert := func() {
		t.Helper()
		wait("INSERT")
		send("\x1b")
	}
	quit := func() {
		t.Helper()
		wait("NORMAL")
		send(":qa!\r")
		wait("wraith-test-complete")
		for {
			select {
			case _, ok := <-p.Events:
				if !ok {
					return
				}
			case <-ctx.Done():
				t.Fatal("terminal did not exit after helper completion")
			}
		}
	}
	firstFragment := true
	fragment := func(text string) {
		b, _ := json.Marshal(text)
		name, identity := "", ""
		if firstFragment {
			name, identity, firstFragment = `"name":"put",`, `"id":"file-one","type":"function",`, false
		}
		stream(fmt.Sprintf(`{"choices":[{"delta":{"tool_calls":[{"index":0,%s"function":{%s"arguments":%s}}]}}]}`, identity, name, b))
	}
	lines := func(prefix string, first, last int) string {
		var out []string
		for i := first; i <= last; i++ {
			out = append(out, fmt.Sprintf("%s-%02d", prefix, i))
		}
		return strings.Join(out, "\n")
	}
	quoted := func(s string) string { b, _ := json.Marshal(s); return string(b) }
	absent := func(path string) {
		t.Helper()
		if _, err := os.Stat(path); !os.IsNotExist(err) {
			t.Fatalf("unexpected file %s: %v", filepath.Base(path), err)
		}
	}
	waitScreen("the status line", func(visible string) bool {
		rows := strings.Split(visible, "\n")
		return strings.Contains(visible, "W R A I T H") && strings.Contains(rows[len(rows)-1], "INSERT")
	})
	if decision == "mouse" {
		send("check mouse selection\x13")
		const header = 5
		phase := func(name string) {
			t.Helper()
			var row, column int
			waitScreen(name+" at the bottom only", func(visible string) bool {
				rows := strings.Split(visible, "\n")
				if row = slices.IndexFunc(rows, func(text string) bool { return strings.Contains(text, name) }); row <= header {
					return false
				}
				column = ansi.StringWidth(rows[row][:strings.Index(rows[row], name)])
				return strings.TrimSpace(rows[header]) == "⠳⢶⠞ WRAITH  02"
			})
			var rgb uint32
			if _, err := fmt.Sscanf(c.Palette().FG, "#%x", &rgb); err != nil {
				t.Fatal(err)
			}
			foreground := fmt.Sprintf("38;2;%d;%d;%d", rgb>>16, (rgb>>8)&255, rgb&255)
			waitScreen(name+" foreground sweep", func(string) bool { return screen.Cells[row][column].Style.FG == foreground })
		}
		phase("waiting for the model")
		stream(`{"choices":[{"delta":{"reasoning_content":"check the local fixture"}}]}`)
		phase("thinking")
		stream(`{"choices":[{"delta":{"content":"intro\n"}}]}`)
		phase("responding")
		content := quoted(lines("row", 1, 40) + "\na界é🙂z")
		stream(fmt.Sprintf(`{"choices":[{"delta":{"content":%s}}]}`, content))
		wait("a界é🙂z")
		send("unsent mouse draft")
		waitScreen("draft and shipped working context", func(visible string) bool {
			return strings.HasPrefix(strings.Split(visible, "\n")[1], "current: check mouse selection") && strings.Contains(visible, " unsent mouse draft")
		})
		firstRow := func(visible string) int {
			for _, row := range strings.Split(visible, "\n") {
				var n int
				if _, err := fmt.Sscanf(strings.TrimSpace(row), "row-%d", &n); err == nil {
					return n
				}
			}
			return 0
		}
		start := firstRow(visible())
		if start <= 3 {
			t.Fatalf("numbered transcript did not overflow: %s", visible())
		}
		send("\x1b[<64;5;5M")
		waitScreen("wheel up three rows", func(visible string) bool { return firstRow(visible) == start-3 })
		send("\x1b[<65;5;5M")
		waitScreen("wheel returns to tail", func(visible string) bool {
			return firstRow(visible) == start && strings.Contains(visible, "a界é🙂z")
		})
		send(" after wheel")
		wait(" unsent mouse draft after wheel")

		y := -1
		for i, row := range strings.Split(visible(), "\n") {
			if strings.Contains(row, "a界é🙂z") {
				y = i
				break
			}
		}
		if y < 0 || screen.Cells[y][3].Text != "界" || screen.Cells[y][3].Width != 2 || screen.Cells[y][5].Text != "é" || screen.Cells[y][5].Width != 1 || screen.Cells[y][6].Text != "🙂" || screen.Cells[y][6].Width != 2 {
			t.Fatalf("unexpected Unicode cell geometry: %s", visible())
		}
		var rgb uint32
		if _, err := fmt.Sscanf(c.Palette().Second, "#%x", &rgb); err != nil {
			t.Fatal(err)
		}
		selection := fmt.Sprintf("48;2;%d;%d;%d", rgb>>16, (rgb>>8)&255, rgb&255)
		send(fmt.Sprintf("\x1b[<0;5;%dM\x1b[<32;6;%dM", y+1, y+1))
		waitScreen("held drag highlight", func(string) bool { return screen.Cells[y][3].Style.BG == selection })
		const notice = 24
		row := strings.Split(visible(), "\n")[notice]
		at := strings.Index(row, "responding")
		if at < 0 {
			t.Fatalf("native activity missing above prompt: %q", row)
		}
		x := ansi.StringWidth(row[:at])
		foreground := screen.Cells[notice][x].Style.FG
		waitScreen("animation repaint during held drag", func(string) bool {
			return screen.Cells[notice][x].Style.FG != foreground && screen.Cells[y][3].Style.BG == selection
		})
		stream(`{"choices":[{"delta":{"content":" held-tail"}}]}`)
		wait("a界é🙂z held-tail")
		send(fmt.Sprintf("\x1b[<32;8;%dM", y+1))
		waitScreen("extended Unicode highlight", func(string) bool {
			return screen.Cells[y][3].Style.BG == selection && screen.Cells[y][4].Style.BG == selection && screen.Cells[y][5].Style.BG == selection
		})
		for _, x := range []int{0, 2, 8} {
			if screen.Cells[y][x].Style.BG == selection {
				t.Fatalf("unselected neighbor %d highlighted", x)
			}
		}
		absent(root + "/copied")
		absent(root + "/copies")
		send(fmt.Sprintf("\x1b[<0;8;%dm", y+1))
		waitScreen("clipboard completion", func(visible string) bool {
			return strings.Contains(visible, "4 characters copied") && !strings.Contains(visible, "4 characters copied to wraith register")
		})
		copied, err := os.ReadFile(root + "/copied")
		copies, copyErr := os.ReadFile(root + "/copies")
		if err != nil || copyErr != nil || string(copied) != "界é🙂" || string(copies) != "x" {
			t.Fatalf("clipboard bytes/once: %q %q, %v/%v", copied, copies, err, copyErr)
		}
		waitScreen("context, draft between rules and statusline after drag", func(visible string) bool {
			rows := strings.Split(visible, "\n")
			return strings.HasPrefix(rows[1], "current: check mouse selection") && strings.HasPrefix(rows[26], "─") && strings.HasPrefix(rows[27], " unsent mouse draft after wheel") && strings.HasPrefix(rows[28], "─") && strings.Contains(rows[29], "NORMAL")
		})

		send(fmt.Sprintf("\x1b[<0;8;%dm", y+1))
		send("\t duplicate-checked")
		wait(" unsent mouse draft after wheel duplicate-checked")
		stream(`{"choices":[{"delta":{},"finish_reason":"stop"}]}`)
		stream("[DONE]")
		waitScreen("idle context hidden", func(visible string) bool {
			return !strings.HasPrefix(strings.Split(visible, "\n")[1], "current:")
		})
		send(strings.Repeat("\x1b[<64;5;5M", 20))
		waitScreen("completed resting answer header", func(visible string) bool {
			return strings.TrimSpace(strings.Split(visible, "\n")[header-1]) == "⠳⢶⠞ WRAITH  02"
		})
		resting := append([]terminal.Cell(nil), screen.Cells[header-1]...)
		send(" idle-checked")
		wait("unsent mouse draft after wheel duplicate-checked idle-checked")
		if !slices.Equal(resting, screen.Cells[header-1]) {
			t.Fatal("completed answer header changed on later repaint")
		}
		leaveInsert()
		quit()
		copies, err = os.ReadFile(root + "/copies")
		if err != nil || string(copies) != "x" || requests.Load() != 1 {
			t.Fatalf("duplicate release repeated a side effect: copies %q, requests %d, error %v", copies, requests.Load(), err)
		}
		absent(marker)
		return
	}
	if decision == "notify" {
		send("check command notification\x13")
		content, _ := json.Marshal(strings.Repeat("reply row\n", 50) + "context-tail")
		stream(fmt.Sprintf(`{"choices":[{"delta":{"content":%s}}]}`, content))
		waitScreen("shipped context above an offscreen prompt", func(visible string) bool {
			rows := strings.Split(visible, "\n")
			return strings.HasPrefix(rows[1], "current: check command notification") && strings.Contains(visible, "context-tail") && !strings.Contains(strings.Join(rows[2:25], "\n"), "check command notification")
		})
		send("unsent context draft")
		wait(" unsent context draft")
		send("\x1b[<0;5;2M")
		stream(`{"choices":[{"delta":{"content":" press-frame"}}]}`)
		waitScreen("press keeps the tail visible", func(visible string) bool {
			rows := strings.Split(visible, "\n")
			return strings.Contains(visible, "context-tail press-frame") && !strings.Contains(strings.Join(rows[2:25], "\n"), "check command notification")
		})
		send("\x1b[<0;5;2m")
		waitScreen("release reaches exact prompt and retains draft", func(visible string) bool {
			rows := strings.Split(visible, "\n")
			return strings.Contains(rows[2], "◆ YOU  01") && strings.Contains(rows[3], "check command notification") && strings.HasPrefix(rows[26], "─") && strings.HasPrefix(rows[27], " unsent context draft") && strings.Contains(rows[29], "NORMAL")
		})
		send("G")
		args, _ := json.Marshal(`{"command":"printf completed > invoked","reason":"local check","notify":true}`)
		stream(fmt.Sprintf(`{"choices":[{"delta":{"tool_calls":[{"index":0,"id":"command-one","type":"function","function":{"name":"request_command","arguments":%s}}]}}]}`, args))
		stream(`{"choices":[{"delta":{},"finish_reason":"tool_calls"}]}`)
		stream("[DONE]")
		waitScreen("approval hides context", func(visible string) bool {
			return strings.Contains(visible, "notifies when finished") && !strings.HasPrefix(strings.Split(visible, "\n")[1], "current:")
		})
		absent(marker)
		for y, row := range screen.Lines(false, "", "") {
			if strings.Contains(ansi.Strip(row), "notifies when finished") {
				send(fmt.Sprintf("\x1b[<0;5;%dM\x1b[<0;5;%dm", y+1, y+1))
				break
			}
		}
		wait("notify on completion")
		absent(marker)
		send("\x1b")
		waitScreen("rejection keeps context hidden", func(visible string) bool {
			return strings.Contains(visible, "you declined the command") && !strings.HasPrefix(strings.Split(visible, "\n")[1], "current:")
		})
		quit()
		absent(marker)
		if requests.Load() != 1 {
			t.Fatal("declining notification request started another model call")
		}
		return
	}
	send("preview a file\x13")
	fragment(`{"path":"preview.txt","before":` + quoted(lines("old", 1, 60)) + `,"content":` + strings.TrimSuffix(quoted(lines("new", 1, 30)), `"`))
	waitScreen("the preview under the shipped working context", func(visible string) bool {
		return strings.HasPrefix(strings.TrimSpace(strings.Split(visible, "\n")[1]), "› preview a file") && strings.Contains(visible, "new-30")
	})
	if !strings.Contains(visible(), " preparing put · preview.txt") || strings.Contains(visible(), "WRAITH  02 ·") {
		t.Fatal("native file preparation missing from the bottom row")
	}
	if strings.Contains(visible(), "incomplete") {
		t.Fatal("unfinished file showed an error")
	}
	absent(marker)
	absent(root + "/preview.txt")
	for y, row := range screen.Lines(false, "", "") {
		if strings.HasPrefix(strings.TrimSpace(ansi.Strip(row)), "⎿ put · preview.txt · generating") {
			send(fmt.Sprintf("\x1b[<0;5;%dM\x1b[<0;5;%dm", y+1, y+1))
			break
		}
	}
	wait("after · active")
	wait("follow on")
	if decision != "" {
		if decision == "revise" {
			send("\x1br")
			wait("change requested before generation finished")
		} else {
			send("\x1bx")
			wait("response rejected before generation finished")
		}
		select {
		case <-requestDone:
		case <-ctx.Done():
			t.Fatal("preview decision did not cancel the provider")
		}
		absent(marker)
		absent(root + "/preview.txt")
		if requests.Load() != 1 {
			t.Fatal("preview decision started a request before submission")
		}
		if decision == "revise" {
			send("use a smaller change\x13")
			wait("revised answer")
			var messages []message
			select {
			case messages = <-second:
			case <-ctx.Done():
				t.Fatal("revised request was not captured")
			}
			var content strings.Builder
			for _, m := range messages {
				if m.Role == "tool" || len(m.ToolCalls) != 0 {
					t.Fatal("unfinished tool request was replayed")
				}
				content.WriteString(m.Content + "\n")
			}
			text := content.String()
			if requests.Load() != 2 || strings.Count(text, "the user asked for a different response") != 1 || strings.Count(text, "use a smaller change") != 1 || strings.Index(text, "the user asked") > strings.Index(text, "use a smaller change") || strings.Contains(text, "new-30") {
				t.Fatalf("wrong revision context: %s", text)
			}
			absent(marker)
			absent(root + "/preview.txt")
		}
		draft := "still typing after " + decision
		send(draft)
		wait(draft)
		leaveInsert()
		quit()
		want := int32(1)
		if decision == "revise" {
			want = 2
		}
		if requests.Load() != want {
			t.Fatal("preview decision produced an extra request before shutdown")
		}
		absent(marker)
		absent(root + "/preview.txt")
		return
	}
	fragment(strings.Trim(quoted("\n"+lines("new", 31, 40)), `"`))
	wait("new-40")
	send("gg")
	wait("new-01")
	paired := false
	for y, row := range screen.Lines(false, "", "") {
		if strings.Contains(row, "old-02") && strings.Contains(row, "new-02") {
			paired = screen.Cells[y][0].Text == "-" && screen.Cells[y][0].Style.FG == "31" && screen.Cells[y][50].Text == "+" && screen.Cells[y][50].Style.FG == "32"
		}
	}
	if !paired {
		t.Fatalf("paired red/green source rows missing:\n%s", visible())
	}
	send("30j")
	wait("new-31")
	send("/new-40")
	waitScreen("preview search input", func(visible string) bool {
		rows := strings.Split(visible, "\n")
		return strings.Contains(rows[len(rows)-1], "follow off · COMMAND · /new-40▏")
	})
	send("\r")
	waitScreen("completed preview search", func(visible string) bool {
		rows := strings.Split(visible, "\n")
		return strings.Contains(rows[len(rows)-1], "follow off · NORMAL ") && strings.Contains(strings.Join(rows[2:len(rows)-1], "\n"), "new-40")
	})

	anchor := ansi.Strip(screen.Lines(false, "", "")[2])
	fragment(strings.Trim(quoted(" anchored"), `"`))
	wait("new-40 anchored")
	if current := ansi.Strip(screen.Lines(false, "", "")[2]); current != anchor {
		t.Fatalf("incoming text moved the scrolled viewport: %q became %q", anchor, current)
	}
	absent(marker)
	send("V")
	wait("VISUAL")
	fragment(strings.TrimPrefix(quoted(" released\n"+lines("new", 41, 60)), `"`) + `}`)
	stream(`{"choices":[{"finish_reason":"tool_calls"}]}`)
	stream("[DONE]")
	wait("generated")
	wait("updates waiting")
	if !strings.Contains(visible(), "new-40 anchored") || strings.Contains(visible(), "released") {
		t.Fatal("final bytes replaced the selected snapshot")
	}
	send("y")
	wait("new-40 anchored released")
	wait("NORMAL")
	send("G")
	wait("new-60")
	if err := p.Resize(80, 24); err != nil {
		t.Fatal(err)
	}
	screen.Resize(80, 24)
	send("gg")
	wait("new-01")
	send(":q\r")
	wait("view full diff")
	absent(root + "/preview.txt")
	if _, err := os.Stat(marker); err != nil {
		t.Fatalf("completed tool did not prepare its change: %v", err)
	}
	if requests.Load() != 1 {
		t.Fatal("preview started another model request")
	}
	send("\x1b")
	wait("declined")
	absent(root + "/preview.txt")
	quit()
}
