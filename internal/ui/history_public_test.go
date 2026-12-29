package ui

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"sync/atomic"
	"testing"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/erdajt/wraith/internal/session"
)

func TestPublicCapturedTurnKeepsAcceptedBoundaryAndRestoresAfterResume(t *testing.T) {
	a, _ := changing(t, "manual")
	a.reading = true
	a.Config.Titles = false
	a.Session.Directory = a.Directory
	a.Client = a.providerClient(a.Config)

	path := filepath.Join(a.Directory, "notes.txt")
	if err := os.WriteFile(path, []byte("original\n"), 0o640); err != nil {
		t.Fatal(err)
	}
	var requests atomic.Int32
	seen := modelCalls(a, func(string) string {
		switch requests.Add(1) {
		case 1:
			return "```wraith-tool\n{\"tool\":\"extension\",\"name\":\"put\",\"arguments\":{\"path\":\"notes.txt\",\"content\":\"host\\n\"}}\n```"
		case 2:
			return "```wraith-run\n{\"command\":\"printf 'command\\n' >> notes.txt; printf 'created\\n' > made.txt\",\"reason\":\"finish the requested files\"}\n```"
		default:
			return "done"
		}
	})
	a.Prompt.Set("write the files")
	a.submit()
	admitted(t, a, a.conversation)
	checkpoint := *a.Session.Messages[0].Checkpoint
	generation := a.generation
	if checkpoint.Unavailable != "" || checkpoint.Boundary != 1 {
		t.Fatalf("initial checkpoint: %+v", checkpoint)
	}

	history, err := a.Store.FileHistory(a.Session.ID)
	if err != nil {
		t.Fatal(err)
	}
	other := fileChange{target: filepath.Join(a.Directory, "other.txt"), Content: "other writer"}
	history, identity, err := prepareCapturedChange(history, other, captureRequest{writer: session.ID(), generation: session.ID(), action: session.ID(), kind: "host"}, 16<<20, 128)
	if err != nil {
		t.Fatal(err)
	}
	if err := a.Store.SaveFileHistory(history); err != nil {
		t.Fatal(err)
	}
	mutation, progress, err := applyCapturedChange(t.Context(), a.Store, &history, identity, other)
	if err != nil || mutation.err != nil || progress != nil {
		t.Fatalf("intervening writer: %v/%v", err, mutation.err)
	}

	a.reading = false
	runWorkspace(t, a, a.next(), func(ctx context.Context, loop func(func() tea.Cmd)) error {
		if err := offeredChange(ctx, loop, a); err != nil {
			return err
		}
		loop(func() tea.Cmd { return a.changeAction("apply") })
		if err := settled(ctx, loop, func() bool { return a.popup != nil && a.popup.Kind == "approval" }); err != nil {
			return err
		}
		loop(func() tea.Cmd { return a.runApproved() })
		if err := settled(ctx, loop, func() bool {
			return requests.Load() == 3 && !a.busy && a.made() == nil && a.historyWork == nil && len(a.capturedJobs) == 0 && len(a.jobs.Snapshot()) == 0
		}); err != nil {
			return err
		}
		history, err = a.Store.FileHistory(a.Session.ID)
		data, readErr := os.ReadFile(path)
		if err != nil || readErr != nil || string(data) != "host\ncommand\n" || len(history.Records) != 4 {
			return fmt.Errorf("public turn: %+v data=%q errors=%v/%v", history, data, err, readErr)
		}
		for i, kind := range []string{"host", "command", "command"} {
			record := history.Records[i+1]
			if record.Kind != kind || record.Status != "settled" || record.Writer != a.Session.ID || record.Generation != generation || record.Group != checkpoint.Boundary || record.Sequence <= checkpoint.Boundary {
				return fmt.Errorf("accepted provenance was replaced with first-capture fallback: %+v", record)
			}
		}
		if len(seen) != 3 {
			return fmt.Errorf("turn made %d provider calls", len(seen))
		}

		root := a.Session.ID
		var resumed <-chan string
		loop(func() tea.Cmd {
			cmd := a.resume(root)
			resumed = modelCalls(a, func(string) string { return "unexpected" })
			chat := a.Client.HTTP.Transport
			a.Client.HTTP.Transport = transport(func(request *http.Request) (*http.Response, error) {
				switch request.URL.Path {
				case "/api/tags":
					return response(`{"models":[{"name":"test-model"}]}`), nil
				case "/api/show":
					return response(`{"capabilities":["completion"],"model_info":{"family.context_length":131072}}`), nil
				case "/api/generate":
					return response(`{"done":true}`), nil
				default:
					return chat.RoundTrip(request)
				}
			})
			return cmd
		})
		if err := settled(ctx, loop, func() bool { return !a.loading }); err != nil {
			return err
		}
		var resumeErr error
		loop(func() tea.Cmd {
			if a.Session.ID != root || a.Session.FileHistory != root {
				resumeErr = fmt.Errorf("resume lost the saved root: %s · %s", a.Session.ID, a.notice)
				return nil
			}
			return a.runCommand("undo")
		})
		if resumeErr != nil {
			return resumeErr
		}
		if err := settled(ctx, loop, func() bool { return a.historyWork == nil }); err != nil {
			return err
		}
		image, err := pinnedFileImage(path)
		made, madeErr := os.Stat(filepath.Join(a.Directory, "made.txt"))
		history, loadErr := a.Store.FileHistory(root)
		if err != nil || loadErr != nil || string(image.Data) != "original\n" || image.State.Mode != 0o640 || !errors.Is(madeErr, os.ErrNotExist) || made != nil || history.Restore != nil || len(history.Records) != 6 || len(resumed) != 0 {
			return fmt.Errorf("resumed public undo: %+v history=%+v errors=%v/%v/%v", image, history, err, loadErr, madeErr)
		}
		for _, record := range history.Records[4:] {
			if record.Kind != "restore" || record.Status != "settled" || record.Writer != root {
				return fmt.Errorf("undo lineage: %+v", record)
			}
		}
		loop(func() tea.Cmd { return a.runCommand("undo") })
		if err := settled(ctx, loop, func() bool { return a.historyWork == nil }); err != nil {
			return err
		}
		again, err := pinnedFileImage(path)
		reopened, loadErr := a.Store.FileHistory(root)
		otherData, otherErr := os.ReadFile(other.target)
		if err != nil || loadErr != nil || otherErr != nil || again.State != image.State || reopened.Next != history.Next || string(otherData) != "other writer" || len(resumed) != 0 {
			return fmt.Errorf("repeat undo changed files, selected another writer or called the model: %v/%v/%v", err, loadErr, otherErr)
		}
		return nil
	})
}

func TestPublicFreshUndoDoesNotCreateHistory(t *testing.T) {
	a := fixture(t)
	a.runCommand("undo")
	drain(t, a)
	if _, err := a.Store.FileHistory(a.Session.ID); !errors.Is(err, os.ErrNotExist) || a.historyWork != nil || a.Session.FileHistory != "" {
		t.Fatalf("fresh undo created authority or retained failed work: %v %s", err, a.notice)
	}
}

func TestPromptCheckpointChecksWritersAtPublication(t *testing.T) {
	for _, owner := range []string{"current", "other"} {
		t.Run(owner, func(t *testing.T) {
			a := fixture(t)
			seen := modelCalls(a, func(string) string { return "done" })
			a.Prompt.Set("while a command runs")
			ready := a.submit()()
			writer := a.Session.ID
			if owner == "other" {
				writer = session.ID()
			}
			id := running(t, a, writer, true)
			a.Update(ready)
			drain(t, a)
			checkpoint := *a.Session.Messages[0].Checkpoint
			if checkpoint.Unavailable != "file-writers-active" || len(seen) != 1 {
				t.Fatalf("late writer did not make checkpoint unavailable: %+v", checkpoint)
			}
			a.jobs.Stop(id, "user")
			a.jobs.Close()
			a.drainJobs()
			a.Prompt.Set("after the command")
			a.submit()
			drain(t, a)
			saved, err := a.Store.Load(a.Session.ID)
			if err != nil || *saved.Messages[0].Checkpoint != checkpoint {
				t.Fatalf("unavailable checkpoint was upgraded: %v", err)
			}
			admitted := 0
			for _, message := range saved.Messages {
				if message.Content != "after the command" {
					continue
				}
				admitted++
				if message.Checkpoint == nil || message.Checkpoint.Unavailable != "" {
					t.Fatalf("new idle prompt remained unavailable: %+v", message.Checkpoint)
				}
			}
			if admitted != 1 {
				t.Fatalf("saved %d idle prompts, want one", admitted)
			}
		})
	}
}
