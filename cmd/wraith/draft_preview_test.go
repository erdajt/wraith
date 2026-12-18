package main

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/charmbracelet/x/ansi"
	"github.com/erdajt/wraith/internal/config"
	"github.com/erdajt/wraith/internal/terminal"
)

func TestInteractiveStreamingFilePreview(t *testing.T) {
	interactiveStreamingFilePreview(t, false)
}

func TestInteractiveRejectStreamingFilePreview(t *testing.T) {
	interactiveStreamingFilePreview(t, true)
}

func interactiveStreamingFilePreview(t *testing.T, reject bool) {
	t.Helper()
	root := t.TempDir()
	t.Setenv("WRAITH_TEST_WORKSPACE", root)
	t.Setenv("TERM", "xterm-256color")
	ctx, cancel := context.WithTimeout(t.Context(), 90*time.Second)
	defer cancel()
	chunks := make(chan string)
	requestDone := make(chan struct{})
	var requests atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost {
			fmt.Fprint(w, `{"data":[{"id":"preview-fixture"}]}`)
			return
		}
		if requests.Add(1) != 1 {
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
	c := config.Default()
	c.AutoStart, c.Titles, c.Animations, c.Tips = false, false, false, true
	c.Clipboard = nil
	c.Provider, c.Model = "openai", "preview-fixture"
	profile := c.Providers[c.Provider]
	profile.BaseURL, profile.APIKey, profile.KeyEnv, profile.ActionProtocol = server.URL, "fixture", "", "native"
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
	run = function(ctx)
		local marker = assert(io.open(%q, "w"))
		marker:write("invoked")
		marker:close()
		local args = ctx.data.arguments
		wraith.invocation.finish(ctx.invocation.id, {
			text = "wrote " .. args.path,
			change = { path = args.path, content = args.content },
		})
	end,
})
`, marker)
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
	wait := func(want string) {
		t.Helper()
		deadline := time.NewTimer(15 * time.Second)
		defer deadline.Stop()
		for !strings.Contains(visible(), want) {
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
	quit := func() {
		t.Helper()
		send("\x1b")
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
	wait("W R A I T H")
	send("preview a file\x13")
	fragment(`{"path":"preview.txt","before":` + quoted(lines("old", 1, 60)) + `,"content":` + strings.TrimSuffix(quoted(lines("new", 1, 30)), `"`))
	wait("new-30")
	if strings.Contains(visible(), "incomplete") {
		t.Fatal("unfinished file showed an error")
	}
	absent(marker)
	absent(root + "/preview.txt")
	for y, row := range screen.Lines(false, "", "") {
		if strings.Contains(ansi.Strip(row), "put · preview.txt") {
			send(fmt.Sprintf("\x1b[<0;5;%dM", y+1))
			break
		}
	}
	wait("after · active")
	wait("follow on")
	if reject {
		send("\x1bx")
		wait("response rejected before generation finished")
		select {
		case <-requestDone:
		case <-ctx.Done():
			t.Fatal("rejection did not cancel the provider")
		}
		absent(marker)
		absent(root + "/preview.txt")
		if requests.Load() != 1 {
			t.Fatal("rejection started another model request")
		}
		send("still typing after rejection")
		wait("still typing after rejection")
		quit()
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
	send("/new-40\r")
	wait("follow off")
	wait("new-40")
	anchor := ansi.Strip(screen.Lines(false, "", "")[2])
	fragment(strings.Trim(quoted(" anchored"), `"`))
	wait("new-40 anchored")
	if ansi.Strip(screen.Lines(false, "", "")[2]) != anchor {
		t.Fatal("incoming text moved the scrolled viewport")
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
