package ui

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"reflect"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/x/ansi"
	"github.com/erdajt/wraith/internal/contextual"
	"github.com/erdajt/wraith/internal/ollama"
	"github.com/erdajt/wraith/internal/runner"
	"github.com/erdajt/wraith/internal/session"
	"github.com/erdajt/wraith/internal/variables"
)

// TestTheShippedTaskListIsWrittenByTheAssistantAndChangedByTheUser has the assistant write its list through the
// tasks package, draws the list as one line above the prompt, lets the user open it and mark an item, and shows
// the assistant the list as it then stands with its next request.
func TestTheShippedTaskListIsWrittenByTheAssistantAndChangedByTheUser(t *testing.T) {
	a := jobsPageApp(t, `{ page = false }`)
	a.Config = a.Config.WithModelContext(a.Session.Model, 1<<17)
	a.Client = a.providerClient(a.Config)
	seen := modelCalls(a, func(string) string { return "noted" })

	var text, row, unknown, line, page, after string
	runWorkspace(t, a, a.announceReady(), func(ctx context.Context, loop func(func() tea.Cmd)) (err error) {
		if err = settled(ctx, loop, func() bool { return offered(a, "todo_write") }); err != nil {
			return err
		}
		text, row, err = asked(ctx, loop, a, "todo_write", `{"items":[{"text":"parse`+strings.Repeat(" ", 16000)+`the pattern","state":"done"},{"text":"build the automaton","state":"in_progress"},{"text":"match the input","state":"pending"}]}`)
		if err != nil {
			return err
		}
		if unknown, _, err = asked(ctx, loop, a, "todo_write", `{"items":[{"text":"build it","state":"active"},{"text":"wait","state":"blocked"}]}`); err != nil {
			return err
		}
		above := func() string {
			for _, shown := range strings.Split(ansi.Strip(a.View()), "\n") {
				if strings.Contains(shown, "▸ ") {
					return strings.TrimSpace(shown)
				}
			}
			return ""
		}
		if err = settled(ctx, loop, func() bool { line = above(); return line != "" }); err != nil {
			return err
		}

		loop(func() tea.Cmd { return a.runCommand("todo") })
		if err = settled(ctx, loop, func() bool { page = readerText(a); return strings.Contains(page, "match the input") }); err != nil {
			return err
		}
		loop(func() tea.Cmd { return a.key(key("j")) })
		loop(func() tea.Cmd { return a.key(key("x")) })
		if err = settled(ctx, loop, func() bool { after = readerText(a); return strings.Contains(after, "✓ build the automaton") }); err != nil {
			return err
		}
		loop(func() tea.Cmd { return a.key(key("q")) })
		loop(func() tea.Cmd { return a.runCommand("todo add write the tests") })
		if err = settled(ctx, loop, func() bool { line = above(); return strings.Contains(line, "2/4") }); err != nil {
			return err
		}

		loop(func() tea.Cmd {
			a.Prompt.Set("go on")
			return a.submit()
		})
		if err = sent(ctx, seen, "go on\n\n<wraith-notification>\nautomated event from wraith; the user did not write this.\ntask list of this conversation, as it stands now. you replace it with todo_write; the user sees it and can change it.\nthe user changed the list after you last wrote it. work from it as it stands now.\n1. [done] parse the pattern\n2. [done] build the automaton\n3. [pending] match the input\n4. [pending] write the tests\n</wraith-notification>"); err != nil {
			return err
		}
		if err = settled(ctx, loop, func() bool { return !a.busy && a.made() == nil }); err != nil {
			return err
		}
		if _, _, err = asked(ctx, loop, a, "todo_write", `{"items":[{"text":"parse the pattern","state":"completed"}]}`); err != nil {
			return err
		}
		for {
			select {
			case all := <-seen:
				if strings.Contains(all, "task list saved: 1 of 1 done. every item is done.") {
					if strings.Contains(all, "task list of this conversation") {
						return errors.New("a list with nothing left to do was sent with the request")
					}
					return nil
				}
			case <-ctx.Done():
				return ctx.Err()
			}
		}
	})

	if !strings.Contains(text, "task list saved: 1 of 3 done. active: build the automaton") || row != "tasks 1/3 · build the automaton" {
		t.Fatalf("what the assistant read, and its row:\n%s\n%s", text, row)
	}
	if !strings.Contains(unknown, "the call failed: item 2 has an unknown state: use pending, active or done") {
		t.Fatalf("what the assistant read of a state there is not:\n%s", unknown)
	}
	if !strings.HasPrefix(page, "✓ parse the pattern\n● build the automaton\n○ match the input") || !strings.Contains(page, "x done/pending") {
		t.Fatalf("the page does not list the items with their keys:\n%s", page)
	}
	if line != "▸ next: match the input · 2/4 · alt+t" {
		t.Fatalf("the line above the prompt reads %q", line)
	}
}

func TestShippedTaskReminderPreservesProtectedEvidence(t *testing.T) {
	for _, kind := range []string{"ordinary", "shared", "withheld"} {
		t.Run(kind, func(t *testing.T) {
			a := jobsPageApp(t, `{ page = false }`)
			a.Variables = variables.NewSnapshot([]variables.Entry{{Name: "HOST", Value: "private.example"}}, nil)
			applyPluginEvents(t, a, a.runCommand("todo add inspect the artifact"))
			client := a.providerClient(a.Config)
			var sent ollama.Request
			calls := 0
			client.HTTP.Transport = transport(func(r *http.Request) (*http.Response, error) {
				calls++
				if err := json.NewDecoder(r.Body).Decode(&sent); err != nil {
					return nil, err
				}
				return response(`{"done":true,"message":{"role":"assistant","content":"noted"}}`), nil
			})

			source := session.New("test-model")
			source.Messages = []session.Message{{Role: "user", Content: "continue"}}
			evidence := session.Evidence{ID: session.ID(), Kind: "result", Command: "inspect", Status: "completed", Output: "visible result at private.example", Hidden: kind == "withheld"}
			if kind != "ordinary" {
				source.Messages = append(source.Messages, evidence.Message())
			}
			before := source.Clone()
			request := ollama.Request{Model: source.Model, Messages: contextual.Messages(source, contextual.Prompt{}), Options: ollama.Options{Context: 1 << 17, Predict: 128}}
			if _, err := client.Chat(t.Context(), request, nil); err != nil {
				t.Fatal(err)
			}
			if calls != 1 || !reflect.DeepEqual(source, before) || !reflect.DeepEqual(request.Messages, contextual.Messages(before, contextual.Prompt{})) {
				t.Fatalf("request changed its source or made %d transport calls", calls)
			}

			want := 2
			if kind != "ordinary" {
				want = 4
			}
			if len(sent.Messages) != want {
				t.Fatalf("got %d messages, want %d", len(sent.Messages), want)
			}

			reminder := sent.Messages[len(sent.Messages)-1]
			if reminder.Role != "user" || strings.Count(reminder.Content, "task list of this conversation") != 1 || !strings.Contains(reminder.Content, "1. [pending] inspect the artifact") || !strings.Contains(reminder.Content, "the user changed the list after you last wrote it") {
				t.Fatalf("missing single task reminder: %+v", reminder)
			}
			if kind == "ordinary" {
				if !strings.HasPrefix(reminder.Content, "continue\n\n<wraith-notification>") {
					t.Fatalf("ordinary user append changed: %q", reminder.Content)
				}
			} else {
				if sent.Messages[1].Content != "continue" || sent.Messages[2].Role != "user" || sent.Messages[2].Content != session.Frame(evidence.Render(a.Variables.Redact)) || !strings.HasPrefix(reminder.Content, "<wraith-notification>") {
					t.Fatalf("evidence and reminder were not kept separate: %+v", sent.Messages)
				}
				if kind == "shared" && !strings.Contains(sent.Messages[2].Content, "visible result at wraith::HOST") || kind == "withheld" && (strings.Contains(sent.Messages[2].Content, "visible result") || !strings.Contains(sent.Messages[2].Content, "output withheld by user")) {
					t.Fatalf("output sharing changed: %q", sent.Messages[2].Content)
				}
			}

			for _, message := range sent.Messages {
				if strings.Contains(message.Content, "private.example") || message.Evidence != nil {
					t.Fatal("private evidence reached transport")
				}
			}
		})
	}
}

// TestTheAssistantGoesBackToStepsItLeftOpen once for each count of finished steps, and not to a list of an earlier
// prompt, after a stop or with the setting off.
func TestTheAssistantGoesBackToStepsItLeftOpen(t *testing.T) {
	const back = "of your task list are open. go on with them"
	list := func(first, second string) string {
		return "```wraith-tool\n" + `{"tool":"extension","name":"todo_write","arguments":{"items":[{"text":"build it","state":"` + first + `"},{"text":"test it","state":"` + second + `"}]}}` + "\n```"
	}
	for name, c := range map[string]struct {
		options string
		says    []string // what the model answers, one after the other
		stop    bool
		prompts int
		backs   int
	}{
		"further each time": {says: []string{list("active", "pending"), "built", list("done", "active"), "that is all", list("done", "done"), "tested"}, backs: 2},
		"no further":        {says: []string{list("active", "pending"), "built", "i need the address of the host"}, backs: 1},
		"an earlier list":   {says: []string{list("active", "pending"), "built", "i need the address", "you are welcome"}, prompts: 1, backs: 1},
		"turned off":        {options: "finish = false", says: []string{list("active", "pending"), "built"}},
		"stopped":           {says: []string{list("active", "pending"), "built"}, stop: true},
	} {
		t.Run(name, func(t *testing.T) {
			a := jobsPageApp(t, `{ page = false, `+c.options+` }`)
			a.Config = a.Config.WithModelContext(a.Session.Model, 1<<17)
			a.Client = a.providerClient(a.Config)
			var calls atomic.Int32
			stopped := make(chan struct{})
			modelCalls(a, func(string) string {
				call := int(calls.Add(1))
				if c.stop && call == 2 {
					<-stopped
				}
				return c.says[min(call, len(c.says))-1]
			})
			backs := func() int { return len(holding(a.Session, back)) }
			runWorkspace(t, a, a.announceReady(), func(ctx context.Context, loop func(func() tea.Cmd)) error {
				if err := settled(ctx, loop, func() bool { return offered(a, "todo_write") }); err != nil {
					return err
				}
				said := func(count int) func() bool {
					return func() bool {
						_, rests := a.resting()
						return rests && int(calls.Load()) == count && backs() == c.backs
					}
				}
				loop(prompt(a, "build and test it"))
				if c.stop {
					if err := settled(ctx, loop, func() bool { return calls.Load() == 2 }); err != nil {
						return err
					}
					loop(func() tea.Cmd { a.interrupt(); close(stopped); return nil })
				}
				if err := settled(ctx, loop, said(len(c.says)-c.prompts)); err != nil {
					return err
				}
				if c.prompts > 0 {
					loop(prompt(a, "thanks"))
				}
				if err := settled(ctx, loop, said(len(c.says))); err != nil {
					return err
				}
				// a call of a package that is still under way would send the assistant back after this.
				time.Sleep(150 * time.Millisecond)
				return settled(ctx, loop, said(len(c.says)))
			})
			if t.Failed() {
				t.Logf("%d calls, sent back %d times: %s", calls.Load(), backs(), a.notice)
			}
		})
	}
}

// TestWorkTheUserStoppedIsNotTakenUpAgain when they share an output afterwards, and a command of their own does not keep
// the assistant from going back to its list.
func TestWorkTheUserStoppedIsNotTakenUpAgain(t *testing.T) {
	const list = "```wraith-tool\n" + `{"tool":"extension","name":"todo_write","arguments":{"items":[{"text":"build it","state":"active"},{"text":"test it","state":"pending"}]}}` + "\n```"
	for name, stops := range map[string]bool{"stopped": true, "a command of the user runs": false} {
		t.Run(name, func(t *testing.T) {
			a := jobsPageApp(t, `{ page = false }`)
			a.Config = a.Config.WithModelContext(a.Session.Model, 1<<17)
			a.Client = a.providerClient(a.Config)
			var calls atomic.Int32
			stopped := make(chan struct{})
			modelCalls(a, func(string) string {
				call := calls.Add(1)
				if call == 1 {
					return list
				}
				if stops && call == 2 {
					<-stopped
				}
				return "that is what it printed"
			})
			backs := func() int { return len(holding(a.Session, "of your task list are open. go on with them")) }
			rests := func(count int) func() bool {
				return func() bool { _, rests := a.resting(); return rests && int(calls.Load()) == count }
			}
			runWorkspace(t, a, a.announceReady(), func(ctx context.Context, loop func(func() tea.Cmd)) error {
				if err := settled(ctx, loop, func() bool { return offered(a, "todo_write") }); err != nil {
					return err
				}
				if !stops {
					loop(func() tea.Cmd { runOwn(t, a, "sleep 20"); return nil })
					loop(prompt(a, "build and test it"))
					return settled(ctx, loop, func() bool { return calls.Load() == 3 && backs() == 1 })
				}
				loop(prompt(a, "build and test it"))
				if err := settled(ctx, loop, func() bool { return calls.Load() == 2 }); err != nil {
					return err
				}
				loop(func() tea.Cmd { a.interrupt(); close(stopped); return nil })
				if err := settled(ctx, loop, rests(2)); err != nil {
					return err
				}
				loop(func() tea.Cmd {
					return a.publishSharedRun(runner.Record{ID: session.ID(), Session: a.Session.ID, Command: "echo hi", Status: "succeeded", Output: "hi", Started: time.Now(), Finished: time.Now()})
				})
				if err := settled(ctx, loop, rests(3)); err != nil {
					return err
				}
				// a call of a package that is still under way would send the assistant back after this.
				time.Sleep(150 * time.Millisecond)
				if err := settled(ctx, loop, rests(3)); err != nil || backs() != 0 {
					return fmt.Errorf("sent back %d times: %w", backs(), err)
				}
				return nil
			})
		})
	}
}
