package ui

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/erdajt/wraith/internal/ollama"
	"github.com/erdajt/wraith/internal/plugin"
)

func TestShippedFileToolsPreviewReceivedArguments(t *testing.T) {
	root := shippedRoot(t, "quill", "WRAITH_QUILL_SOURCE", "quill")
	for _, supported := range []bool{true, false} {
		for _, tc := range []struct {
			name, arguments, body, before string
			preview                       plugin.ToolPreview
		}{
			{"read", `{"path":"existing.txt","offset":`, `{"path":"existing.txt","offset":`, "", plugin.ToolPreview{Subject: "/path"}},
			{"write", `{"path":"new.txt","content":"first\n界`, "first\n界", "", plugin.ToolPreview{Subject: "/path", Text: "/content"}},
			{"edit", `{"path":"existing.txt","old_string":"old fragment","new_string":"new\n界`, "new\n界", "old fragment", plugin.ToolPreview{Subject: "/path", Text: "/new_string", Before: "/old_string"}},
		} {
			t.Run(fmt.Sprintf("%s/previews=%t", tc.name, supported), func(t *testing.T) {
				source := `require("quill").setup()`
				if !supported {
					source = "wraith.capabilities.tool_previews = nil\n" + source
				}
				a := pluginFixture(t, source, root)
				a.Directory = t.TempDir()
				a.Config.Terminal.Directory = a.Directory
				path := keep(t, a, "existing.txt", "local file sentinel\n")
				a.Client = a.providerClient(a.Config)
				runWorkspace(t, a, nil, func(_ context.Context, loop func(func() tea.Cmd)) error {
					loop(func() tea.Cmd {
						registered := false
						for _, tool := range a.pluginManifest.Tools {
							registered = registered || tool.Name == tc.name
							want := plugin.ToolPreview{}
							if supported && tool.Name == tc.name {
								want = tc.preview
							}
							if (tool.Name == tc.name || !supported) && tool.Preview != want {
								t.Errorf("wrong registered preview: %+v", tool)
							}
						}
						if !registered {
							t.Error("file tool was not registered")
							return nil
						}
						a.busy, a.focus, a.partial.Role = true, "chat", "assistant"
						a.startDrafts(nil)
						a.takeDrafts(streamMsg{Chunk: ollama.Response{Drafts: []ollama.CallDelta{{Name: tc.name, Arguments: tc.arguments}}}})
						a.refreshDrafts(a.drafts)
						body, before := tc.arguments, ""
						if supported {
							body, before = tc.body, tc.before
							name := "existing.txt"
							if tc.name == "write" {
								name = "new.txt"
							}
							if len(a.drafts.sources) != 1 || a.drafts.sources[0].title() != tc.name+" · "+name {
								t.Error("generating request lost its path label")
							}
						}
						found, tail := false, false
						for row, line := range a.transcript(a.chatWidth()) {
							if line.Section == "draft-header" {
								a.chatCursor, found = row, true
							}
							if line.Section == "draft-body" && strings.Contains(line.Text, strings.Split(body, "\n")[0]) {
								tail = true
							}
						}
						if !found || !tail {
							t.Error("received request has no inline header or content")
							return nil
						}
						a.Update(tea.KeyMsg{Type: tea.KeyEnter})
						if a.inspection == nil {
							t.Error("enter did not open received request")
							return nil
						}
						p := a.inspection.Preview
						if p.readers[p.active].Buffer.String() != body || (p.readers[1] != nil) != (before != "") || before != "" && p.readers[0].Buffer.String() != before {
							t.Error("preview did not preserve received fragments")
						}
						a.feedInput(":q")
						a.Update(tea.KeyMsg{Type: tea.KeyEnter})
						if a.inspection != nil || a.editing || a.call != nil || a.pendingTool != nil || a.proposal != nil || a.held != nil || len(a.jobs.Snapshot()) != 0 || len(a.Session.Messages) != 0 {
							t.Error("inspection dispatched work or failed to return")
						}
						return nil
					})
					return nil
				})
				if data, err := os.ReadFile(path); err != nil || string(data) != "local file sentinel\n" {
					t.Fatalf("preview changed local file: %q, %v", data, err)
				}
				if _, err := os.Stat(filepath.Join(a.Directory, "new.txt")); !os.IsNotExist(err) {
					t.Fatalf("preview created a file: %v", err)
				}
			})
		}
	}
}
