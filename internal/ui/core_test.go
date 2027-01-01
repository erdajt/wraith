package ui

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"go/ast"
	"go/parser"
	"go/token"
	"io"
	"io/fs"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"testing"

	tea "github.com/charmbracelet/bubbletea"

	"github.com/erdajt/wraith/internal/distribution"
	"github.com/erdajt/wraith/internal/session"
)

// coreApp has no feature registered: no tool, no gate, nothing the assistant is told of and nothing asked before a
// turn. it answers every request with what reply says, and keeps what was sent. an empty reply is a server that cannot
// be reached.
func coreApp(t *testing.T, reply func(asked string) string) (*App, *[]string) {
	t.Helper()
	a := fixture(t)
	sent := &[]string{}
	a.Client.HTTP.Transport = transport(func(r *http.Request) (*http.Response, error) {
		body, err := io.ReadAll(r.Body)
		if err != nil {
			return nil, err
		}
		*sent = append(*sent, string(body))
		text := reply(string(body))
		if text == "" {
			return nil, errors.New("no route")
		}
		content, _ := json.Marshal(text)
		return response(`{"done":true,"done_reason":"stop","message":{"role":"assistant","content":` + string(content) + `}}`), nil
	})
	return a, sent
}

// TestTheCoreTalksWithoutAnyFeature sends the words of the user with general instructions alone, and keeps the answer.
func TestTheCoreTalksWithoutAnyFeature(t *testing.T) {
	a, sent := coreApp(t, func(string) string { return "hello yourself" })
	a.Prompt.Set("hello")
	a.submit()
	drain(t, a)

	if len(*sent) != 1 || !strings.Contains((*sent)[0], "hello") {
		t.Fatalf("%d requests · %q", len(*sent), a.notice)
	}
	for _, feature := range []string{`"tools"`, "wraith-tool", "wraith-run", "request_command", "approv", "execution", "job", "terminal snapshot", "to run."} {
		if strings.Contains((*sent)[0], feature) {
			t.Fatalf("the core speaks of %s: %s", feature, (*sent)[0])
		}
	}
	saved, err := a.Store.LoadDirectory(a.Session.ID, a.Directory)
	if err != nil || len(saved.Messages) != 2 || saved.Messages[1].Content != "hello yourself" {
		t.Fatalf("saved %+v, %v", saved.Messages, err)
	}
	offered := fmt.Sprint(a.helpItems(), a.pluginCommands(""))
	if strings.Contains(offered, "background") || !strings.Contains(offered, "compact") {
		t.Fatalf("a command is offered that has nothing to act on: %s", offered)
	}
}

// TestTheCoreRunsAConversationBesideTheScreen ends it by itself, and tells the user of one that got no answer.
func TestTheCoreRunsAConversationBesideTheScreen(t *testing.T) {
	a, _ := coreApp(t, func(asked string) string {
		if strings.Contains(asked, "lose the way") {
			return ""
		}
		return "found it"
	})
	for _, prompt := range []string{"look for it", "lose the way"} {
		c, _, err := a.startConversation(conversationSpec{Prompt: prompt})
		if err != nil {
			t.Fatal(err)
		}
		pump(t, a, "the conversation to end", func() bool { return len(a.background) == 0 })
		saved, err := a.Store.LoadDirectory(c.Session.ID, a.Directory)
		if err != nil || len(saved.Messages) == 0 || saved.Messages[0].Content != prompt {
			t.Fatalf("saved %+v, %v", saved.Messages, err)
		}
		if last := saved.Messages[len(saved.Messages)-1]; prompt == "look for it" && last.Content != "found it" {
			t.Fatalf("the answer is not kept: %+v", last)
		}
		if prompt == "lose the way" && !strings.Contains(a.notice, "ended: ollama") {
			t.Fatalf("the user was not told: %q", a.notice)
		}
	}
}

// TestTheCoreCompacts replaces the older turns with a memory, and /archives brings them back.
func TestTheCoreCompacts(t *testing.T) {
	a, _ := coreApp(t, func(string) string { return `{"summary":"on it","facts":["the port is 8080"],"missing":[]}` })
	for range 4 {
		a.Session.Messages = append(a.Session.Messages, session.Message{Role: "user", Content: "look"}, session.Message{Role: "assistant", Content: "it is the same"})
	}
	a.runCommand("compact")
	drain(t, a)
	if a.Session.Summary != "on it" || len(a.Session.Messages) != 4 || len(a.Session.Archives) != 1 || a.Session.Compactions != 1 {
		t.Fatalf("%q, %d messages, %d archives · %q", a.Session.Summary, len(a.Session.Messages), len(a.Session.Archives), a.notice)
	}

	a.runCommand("archives")
	if a.popup == nil || len(a.popup.Items) != 1 || a.popup.Items[0].Label == a.popup.Items[0].Detail {
		t.Fatalf("the archives do not say when they were made: %+v", a.popup)
	}
	if a.key(tea.KeyMsg{Type: tea.KeyEnter}); len(a.Session.Messages) != 8 || a.Session.Summary != "" {
		t.Fatalf("the archive is not restored: %d messages · %q", len(a.Session.Messages), a.notice)
	}
}

// TestTheCoreLeavesABlockAsText runs nothing and corrects nothing where no tool is offered.
func TestTheCoreLeavesABlockAsText(t *testing.T) {
	block := "```wraith-tool\n{\"tool\":\"extension\",\"name\":\"request_command\",\"arguments\":{\"command\":\"true\",\"reason\":\"r\"}}\n```"
	a, sent := coreApp(t, func(string) string { return block })
	a.Prompt.Set("run it")
	a.submit()
	drain(t, a)
	if m := a.Session.Messages; len(*sent) != 1 || len(m) != 2 || strings.TrimSpace(m[1].Content) != block || m[1].Call != nil || len(a.jobs.Snapshot()) != 0 {
		t.Fatalf("%d requests, %+v · %q", len(*sent), m, a.notice)
	}
}

// TestAnEndOnScreenIsNotToldTwice leaves what went wrong as the conversation itself says it.
func TestAnEndOnScreenIsNotToldTwice(t *testing.T) {
	a, _ := coreApp(t, func(string) string { return "" })
	c, _, err := a.startConversation(conversationSpec{Prompt: "lose the way", Label: "scout"})
	if err != nil {
		t.Fatal(err)
	}
	a.watch(c.Session.ID)
	pump(t, a, "the conversation to end", func() bool { return c.ended })
	if a.conversation != c || !strings.Contains(a.notice, "no route") || strings.Contains(a.notice, "scout") {
		t.Fatalf("got %q", a.notice)
	}
}

// TestTheCoreNamesNoPackage looks in every text of the program for a shipped package and for a command or tool of one.
// the word command alone is no name.
// what is left reads what older builds saved, and asks the manager for its own page.
func TestTheCoreNamesNoPackage(t *testing.T) {
	allowed := map[string]string{
		"config/moved.go":             "approval rift statusline agents tasks veil",
		"contextual/earlier.go":       "request_command task_output task_search task_stop",
		"ui/plugin_reload.go":         "shroud",
		"plugin/extension_api.go":     "approval",
		"session/session.go":          "agents",
		"contextual/compact_retry.go": "tasks",
	}
	a := fixture(t)
	runWorkspace(t, a, shipped(t, a, ""), func(ctx context.Context, loop func(func() tea.Cmd)) error {
		return settled(ctx, loop, func() bool { return a.withheld() == "" && len(a.pluginManifest.Tools) > 12 })
	})
	manifest, err := distribution.Defaults(2)
	if err != nil {
		t.Fatal(err)
	}
	var packages, inside []string
	for _, entry := range manifest.Packages {
		// themes is a word of the core too.
		if entry.Name != "command" && entry.Name != "themes" {
			packages = append(packages, entry.Name)
		}
		inside = append(inside, `\b(packages|wraith)\.`+entry.Name+`\b`)
		if entry.Name != "command" && entry.Name != "approval" && entry.Name != "themes" {
			inside = append(inside, `\b`+entry.Name+`\b`)
		}
	}
	for _, tool := range a.pluginManifest.Tools {
		if strings.Contains(tool.Name, "_") {
			inside = append(inside, `\b`+tool.Name+`\b`)
		}
	}
	for _, command := range a.pluginManifest.Commands {
		inside = append(inside, `(^|[\s(])[/:]`+regexp.QuoteMeta(command.Name)+`\b`)
	}
	if len(packages) < 9 || len(inside) < 15 {
		t.Fatalf("only %d packages with %d names", len(packages), len(inside))
	}
	named := regexp.MustCompile(strings.Join(inside, "|"))

	look := func(path string, entry fs.DirEntry, err error) error {
		if err != nil || !strings.HasSuffix(path, ".go") || strings.HasSuffix(path, "_test.go") {
			return err
		}
		file, err := parser.ParseFile(token.NewFileSet(), path, nil, 0)
		if err != nil {
			return err
		}
		ast.Inspect(file, func(node ast.Node) bool {
			literal, ok := node.(*ast.BasicLit)
			if !ok || literal.Kind != token.STRING {
				return true
			}
			text, _ := strconv.Unquote(literal.Value)
			name := strings.Trim(named.FindString(text), " \n/:")
			if slices.Contains(packages, text) {
				name = text
			}
			if name != "" && !slices.Contains(strings.Fields(allowed[filepath.ToSlash(path[3:])]), name) {
				t.Errorf("%s names %s: %.120q", path, name, text)
			}
			return true
		})
		return nil
	}
	if err := errors.Join(filepath.WalkDir("..", look), filepath.WalkDir("../../cmd", look)); err != nil {
		t.Fatal(err)
	}
}

// TestTheCommandsOfTheCoreAreWrittenDown compares them with the list of what is in the core.
func TestTheCommandsOfTheCoreAreWrittenDown(t *testing.T) {
	data, err := os.ReadFile("../../docs/architecture.md")
	if err != nil {
		t.Fatal(err)
	}
	_, section, _ := strings.Cut(string(data), "## what is in the core\n")
	section, _, _ = strings.Cut(section, "\n## ")
	var written, core []string
	for _, match := range regexp.MustCompile("`/([a-z-]+)`").FindAllStringSubmatch(section, -1) {
		written = append(written, match[1])
	}
	for _, spec := range commandSpecs {
		core = append(core, spec.Name)
	}
	slices.Sort(written)
	slices.Sort(core)
	if !slices.Equal(written, core) {
		t.Fatalf("written down are\n%v\nand there are\n%v", written, core)
	}
}
