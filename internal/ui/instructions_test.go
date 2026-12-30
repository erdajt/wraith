package ui

import (
	"context"
	"encoding/json"
	"flag"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/erdajt/wraith/internal/contextual"
	"github.com/erdajt/wraith/internal/ollama"
	"github.com/erdajt/wraith/internal/session"
	"github.com/erdajt/wraith/internal/variables"
)

var record = flag.Bool("record", false, "write what the assistant is told as it is now")

// toldBy sends the next request of a conversation and returns its system message.
func toldBy(t *testing.T, a *App) string {
	t.Helper()
	system := ""
	client := a.providerClient(a.Config)
	client.Variables = a.Variables
	client.HTTP.Transport = transport(func(r *http.Request) (*http.Response, error) {
		var body ollama.Request
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
			return nil, err
		}
		system = body.Messages[0].Content
		data, _ := json.Marshal(ollama.Response{Done: true, Message: session.Message{Role: "assistant", Content: "ready"}})
		return response(string(data)), nil
	})
	if _, err := client.ChatWithRepair(t.Context(), a.chatRequest(a.Session, nil), nil); err != nil {
		t.Fatal(err)
	}
	return system
}

// TestWhatTheAssistantIsToldInEveryModeIsRecorded keeps the whole system message, which names no field of work, and
// counts it for compaction as the request does, but for the length of a private name.
func TestWhatTheAssistantIsToldInEveryModeIsRecorded(t *testing.T) {
	field := regexp.MustCompile(`(?i)security|vulnerab|\bcves?\b|pentest|exploit|malware|reverse engineering|incident|\bscans?\b|\blab\b`)
	for _, name := range []string{"manual", "auto", "blocks", "dangerous-over-blocks", "auto-text", "blocks-text"} {
		t.Run(name, func(t *testing.T) {
			mode, rest, _ := strings.Cut(name, "-")
			starts := mode
			if mode == "dangerous" {
				starts = "blocks"
			}
			a, _ := commanding(t, starts, "", echoExtension)
			if starts != mode {
				runWorkspace(t, a, a.runCommand("mode "+mode), func(ctx context.Context, loop func(func() tea.Cmd)) error {
					return settled(ctx, loop, func() bool { return strings.Contains(a.notice, mode) })
				})
			}
			if a.Info.Capabilities = []string{"tools"}; rest == "text" {
				a.Info.Capabilities = nil
			}
			a.Instructions = "prefer make over scripts"
			profile := a.Config.Providers[a.Config.Provider]
			profile.SystemPrompt = "answer in english"
			a.Config.Providers[a.Config.Provider] = profile
			a.Variables = variables.NewSnapshot([]variables.Entry{{Name: "HOST", Value: "private.example"}}, nil)
			a.Session.Messages = []session.Message{{Role: "user", Content: "look at private.example"}}
			a.Client = a.providerClient(a.Config)

			request := a.chatRequest(a.Session, nil)
			if len(request.Offers) != 2 {
				t.Fatalf("offers %+v", request.Offers)
			}
			p, err := a.countedPrompt(a.Session)
			if used, e := a.Client.Estimate(request); err != nil || e != nil || max(used, contextual.Used(a.Session, p))-min(used, contextual.Used(a.Session, p)) > 2 {
				t.Fatalf("compaction counts %d of %d tokens: %v, %v", contextual.Used(a.Session, p), used, err, e)
			}

			told := toldBy(t, a) + "\n"
			if found := field.FindString(told); found != "" || strings.Contains(told, "private.example") {
				t.Fatalf("it names a field of work, %q, or a private value", found)
			}
			path := filepath.Join("testdata", "instructions", name+".txt")
			if *record {
				if err := os.WriteFile(path, []byte(told), 0o644); err != nil {
					t.Fatal(err)
				}
			}
			if want, err := os.ReadFile(path); err != nil || told != string(want) {
				t.Fatalf("the assistant is told something else (%v):\n%s", err, told)
			}
		})
	}
}

// TestAFeatureThatIsGoneSaysNothing leaves out what is said of commands without a tool for them, and of calls without any.
func TestAFeatureThatIsGoneSaysNothing(t *testing.T) {
	a, _ := echoing(t, "")
	if told := toldBy(t, a); strings.Contains(told, "request_command") || strings.Contains(told, "Commands:") || !strings.Contains(told, callsText) {
		t.Fatalf("without a tool for commands:\n%s", told)
	}
	a.pluginManifest.ToolCatalog = nil
	if told := toldBy(t, a); told != contextual.System {
		t.Fatalf("without any tool:\n%s", told)
	}
}

// TestALimitThatIsOffIsNotTold speaks of the calls made without asking only where there is a limit to them.
func TestALimitThatIsOffIsNotTold(t *testing.T) {
	a, _ := echoing(t, "")
	for limit, told := range map[int]bool{0: false, 7: true} {
		a.Config.Execution.ToolCalls = limit
		if strings.Contains(a.callsSection(), "at most") != told {
			t.Fatalf("limit %d: %s", limit, a.callsSection())
		}
	}
}

// TestAHookMayChangeWhatAFeatureSays gives a package the instructions of every feature, and not how a call is written.
func TestAHookMayChangeWhatAFeatureSays(t *testing.T) {
	a, _ := commanding(t, "manual", "", `
wraith.hooks.add("before_request", function(ctx)
  local system = ctx.request.messages[1]
  assert(system.role == "system" and not system.content:find("How to call:", 1, true))
  local at = system.content:find("Commands:", 1, true)
  system.content = system.content:sub(1, at - 1) .. "Commands: only ls."
  return {request=ctx.request}
end)`)
	told := toldBy(t, a)
	if !strings.Contains(told, "Commands: only ls.\n\nHow to call:") || strings.Contains(told, freshShell) || slices.Contains(strings.Split(told, "\n"), "Commands:") {
		t.Fatalf("got\n%s", told)
	}
}

// TestCompactionHidesWhatIsPrivate gives the values the user set to what cuts the messages.
func TestCompactionHidesWhatIsPrivate(t *testing.T) {
	a := fixture(t)
	a.environmentCommand("set TARGET=/srv/private.example", false)
	modelCalls(a, func(string) string { return `{"summary":"on it","facts":["the port is 8080"],"missing":[]}` })
	for range 12 {
		a.Session.Messages = append(a.Session.Messages, session.Message{Role: "user", Content: strings.Repeat("look at /srv/private.example/app ", 20)}, session.Message{Role: "assistant", Content: strings.Repeat("it is the same ", 60)})
	}
	a.runCommand("compact")
	drain(t, a)
	if facts := strings.Join(a.Session.Facts, "\n"); a.Session.Summary == "" || strings.Contains(facts, "private.example") || !strings.Contains(facts, ": wraith::TARGET/app") {
		t.Fatalf("%q · %s", a.notice, facts)
	}
}

// TestCompactionCountsWhatTheRequestAdds refuses a memory that leaves no room for the tools and how they are called.
func TestCompactionCountsWhatTheRequestAdds(t *testing.T) {
	a, _ := echoing(t, "")
	seen := modelCalls(a, func(string) string { return `{"summary":"on it","facts":["the port is 8080"],"missing":[]}` })
	a.Config.ReplyLimit = 1000
	for range 12 {
		a.Session.Messages = append(a.Session.Messages, session.Message{Role: "user", Content: strings.Repeat("look again ", 60)}, session.Message{Role: "assistant", Content: strings.Repeat("it is the same ", 60)})
	}
	compacted := func(context int) compactMsg {
		a.Config.Context, a.busy, a.compacting = context, false, false
		a.startCompact()
		if !a.compacting {
			t.Fatal(a.notice)
		}
		for {
			select {
			case <-seen:
			case event := <-a.events:
				if done, ok := event.(compactMsg); ok {
					return done
				}
			}
		}
	}

	p, err := a.countedPrompt(a.Session)
	if err != nil {
		t.Fatal(err)
	}
	needs := func(done compactMsg) int { return contextual.Used(done.Session, p) + a.Config.ReplyLimit + 128 }
	first := compacted(1 << 16)
	if first.Err != nil || p.Added == 0 {
		t.Fatal(first.Err, p.Added)
	}
	for context := needs(first) + 20; ; context-- {
		done := compacted(context)
		if done.Err != nil {
			if !strings.Contains(done.Err.Error(), "still exceed the context window") || context < needs(first)-50 {
				t.Fatalf("refused at %d: %v", context, done.Err)
			}
			return
		}
		if needs(done) > context {
			t.Fatalf("a memory that needs %d was kept in a context of %d", needs(done), context)
		}
	}
}

// TestPackagesTellTheAssistantBetweenTheFeaturesAndTheUser sends what a package added before the words of the provider and
// the user, without private values, and counts it.
func TestPackagesTellTheAssistantBetweenTheFeaturesAndTheUser(t *testing.T) {
	a := pluginFixture(t, `wraith.instructions.add("notes", "notes are on private.example")`)
	a.Instructions = "the user's words"
	a.Variables = variables.NewSnapshot([]variables.Entry{{Name: "HOST", Value: "private.example"}}, nil)
	told := toldBy(t, a)
	added, user := strings.Index(told, "notes are on wraith::HOST"), strings.Index(told, "the user's words")
	if added < strings.Index(told, contextual.System[:40]) || user < added || strings.Contains(told, "private.example") {
		t.Fatalf("told:\n%s", told)
	}
	if a.runCommand("context"); !strings.HasSuffix(a.notice, "instructions: init.lua ~10") {
		t.Fatal(a.notice)
	}
}
