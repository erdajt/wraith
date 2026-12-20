package ui

import (
	"context"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/erdajt/wraith/internal/diff"
	"github.com/erdajt/wraith/internal/runner"
	"github.com/erdajt/wraith/internal/session"
	"github.com/erdajt/wraith/internal/variables"
	"golang.org/x/sys/unix"
)

func TestCapturedCommandOutcomes(t *testing.T) {
	for _, name := range []string{"write", "nonzero", "delete and empty create", "empty delete", "unchanged", "fifo", "no start", "home"} {
		t.Run(name, func(t *testing.T) {
			storage, history, change, request := capturedChangeFixture(t, false)
			directory := filepath.Dir(change.target)
			command := runner.Record{ID: request.action, Session: request.writer, Generation: request.generation, Directory: directory, Shell: "/bin/sh", Environment: os.Environ(), Command: "printf 'changed\n' > notes; printf 'new\n' > made"}
			if name == "nonzero" {
				command.Command += "; exit 7"
			}
			if name == "delete and empty create" || name == "empty delete" {
				command.Command = ": >> notes; rm notes; : > made"
				if name == "empty delete" {
					if err := os.WriteFile(change.target, nil, 0o640); err != nil {
						t.Fatal(err)
					}
				}
			}
			if name == "unchanged" {
				command.Command = ": >> notes"
			}
			if name == "fifo" {
				command.Command += "; rm made; mkfifo made"
			}
			if name == "home" {
				command.Environment = append(command.Environment, "HOME="+t.TempDir(), "HOME="+directory)
				command.Command = "printf 'changed\n' > notes; printf 'new\n' > ~/made"
			}
			candidate, identity, err := prepareCapturedCommand(t.Context(), history, command, 1, 1024, 16)
			if err != nil || history.Next != 1 || len(history.Records) != 0 {
				t.Fatalf("prepare: %v", err)
			}
			if err := storage.SaveFileHistory(candidate); err != nil {
				t.Fatal(err)
			}
			reserved, err := storage.FileHistory(history.Root)
			if err != nil {
				t.Fatal(err)
			}
			if err := guardCapturedCommand(candidate, identity, command); err != nil {
				t.Fatal(err)
			}

			jobs := runner.History{Root: t.TempDir()}
			if name == "no start" {
				manager := runner.NewManager(jobs, 1)
				manager.Close()
				if err := manager.Start(t.Context(), command, time.Second); err == nil {
					t.Fatal("closed manager launched a command")
				}
				if err := os.Remove(change.target); err != nil {
					t.Fatal(err)
				}
				if err := unix.Mkfifo(change.target, 0o600); err != nil {
					t.Fatal(err)
				}
			} else {
				finished, err := jobs.Run(t.Context(), command, nil)
				if err != nil || finished.Finished.IsZero() || name == "nonzero" && finished.ExitCode != 7 || name != "nonzero" && finished.ExitCode != 0 {
					t.Fatalf("actual command: %+v, %v", finished, err)
				}
			}
			observed, err := observeCapturedCommand(candidate, identity, name != "no start", variables.Snapshot{})
			if err != nil || (observed.err != nil) != (name == "fifo") {
				t.Fatalf("observation: %v, %v", err, observed.err)
			}
			if err := saveCaptureProgress(storage, &candidate, observed.progress); err != nil {
				t.Fatal(err)
			}
			saved, err := storage.FileHistory(history.Root)
			if err != nil || saved.Next != uint64(identity.count)+1 || len(saved.Records) != identity.count {
				t.Fatalf("durable command outcomes: %v", err)
			}
			for i, record := range saved.Records {
				if record.Writer != command.Session || record.Generation != command.Generation || record.Action != command.ID || !reflect.DeepEqual(record.Before, reserved.Records[i].Before) {
					t.Fatal("command lost its fixed identity or baseline")
				}
				if name == "no start" || name == "fifo" && i == 1 {
					want := "cancelled"
					if name == "fifo" {
						want = "uncertain"
					}
					if record.Status != want || record.After != nil {
						t.Fatal("unobserved output fabricated an effect")
					}
					continue
				}
				current, err := pinnedFileImage(record.Path)
				want := "changed\n"
				if i == 1 {
					want = "new\n"
				}
				if name == "unchanged" {
					want = "original\n"
				}
				if name == "delete and empty create" || name == "empty delete" {
					want = ""
					if current.State.Exists != (i == 1) {
						t.Fatal("empty text erased creation/removal identity")
					}
				}
				if err != nil || record.Status != "settled" || record.After == nil || *record.After != current.State || string(current.Data) != want {
					t.Fatalf("unexpected literal output: %+v, %v", current, err)
				}
			}
			wantRows := 2
			if name == "unchanged" || name == "no start" {
				wantRows = 0
			}
			if name == "fifo" {
				wantRows = 1
			}
			if len(observed.writes) != wantRows {
				t.Fatalf("display rows: %d", len(observed.writes))
			}
			for _, write := range observed.writes {
				if len(write.before) != 0 {
					t.Fatal("presentation retained raw before bytes")
				}
			}
		})
	}
}

func TestCommandCapturePreparation(t *testing.T) {
	for _, name := range []string{"aliases", "zero", "seventeen", "binary", "large", "symlink", "missing parent", "budget", "overlap", "action reuse", "cancel", "parent traversal", "missing home", "empty home", "unclean home", "nil environment", "cwd file"} {
		t.Run(name, func(t *testing.T) {
			storage, history, change, request := capturedChangeFixture(t, false)
			command := runner.Record{ID: request.action, Session: request.writer, Generation: request.generation, Directory: filepath.Dir(change.target), Environment: []string{}, Command: ": > notes"}
			ctx, cancel := context.WithCancel(t.Context())
			defer cancel()
			budget := 1024
			switch name {
			case "aliases":
				command.Command += "; : > ./notes"
			case "zero":
				command.Command = "printf hello"
			case "seventeen":
				command.Command = "tee " + strings.Join(strings.Fields("a b c d e f g h i j k l m n o p q"), " ")
			case "binary", "large":
				data := []byte{0xff}
				if name == "large" {
					data = []byte(strings.Repeat("x", changeLimit+1))
				}
				if err := os.WriteFile(change.target, data, 0o640); err != nil {
					t.Fatal(err)
				}
			case "symlink":
				command.Command = ": > link"
				if err := os.Symlink(change.target, filepath.Join(command.Directory, "link")); err != nil {
					t.Fatal(err)
				}
			case "missing parent":
				command.Command = ": > missing/notes"
			case "budget":
				command.Command += "; : > second"
				budget = len(change.before.Data)
				if err := os.WriteFile(filepath.Join(command.Directory, "second"), []byte("x"), 0o600); err != nil {
					t.Fatal(err)
				}
			case "overlap", "action reuse":
				var err error
				history, _, err = prepareCapturedChange(history, change, request, 1024, 16)
				if err != nil {
					t.Fatal(err)
				}
				if name == "overlap" {
					command.ID = session.ID()
				} else {
					command.Command = ": > other"
				}
			case "cancel":
				cancel()
			case "parent traversal":
				command.Command = ": > sub/../notes"
			case "missing home", "empty home", "unclean home":
				command.Command = ": > ~/notes"
				if name == "empty home" {
					command.Environment = []string{"HOME="}
				}
				if name == "unclean home" {
					command.Environment = []string{"HOME=" + command.Directory + "/.."}
				}
			case "nil environment":
				command.Environment = nil
			case "cwd file":
				command.Directory, command.Command = change.target, ": > "+change.target
			}
			if err := storage.SaveFileHistory(history); err != nil {
				t.Fatal(err)
			}
			before, err := os.ReadFile(change.target)
			if err != nil {
				t.Fatal(err)
			}
			info, err := os.Stat(change.target)
			if err != nil {
				t.Fatal(err)
			}
			var second session.FileImage
			if name == "budget" {
				second, err = pinnedFileImage(filepath.Join(command.Directory, "second"))
				if err != nil {
					t.Fatal(err)
				}
			}
			candidate, identity, err := prepareCapturedCommand(ctx, history, command, 1, budget, 16)
			valid := name == "aliases" || name == "zero"
			if (err == nil) != valid || !valid && !reflect.DeepEqual(candidate, history) {
				t.Fatalf("preparation partially accepted unsupported outputs: %v", err)
			}
			if name == "aliases" && (identity.count != 1 || candidate.Next != 2) || name == "zero" && (identity.count != 0 || !reflect.DeepEqual(candidate, history)) {
				t.Fatal("inference confused aliases, uncaptured commands or capacity")
			}
			saved, err := storage.FileHistory(history.Root)
			if err != nil || !reflect.DeepEqual(saved, history) {
				t.Fatal("preparation changed durable authority")
			}
			after, err := os.ReadFile(change.target)
			if err != nil || string(after) != string(before) {
				t.Fatal("preparation changed project bytes")
			}
			current, err := os.Stat(change.target)
			if err != nil || !os.SameFile(info, current) || info.Mode() != current.Mode() || info.ModTime() != current.ModTime() {
				t.Fatal("preparation changed project identity")
			}
			if name == "budget" {
				current, err := pinnedFileImage(filepath.Join(command.Directory, "second"))
				if err != nil || !reflect.DeepEqual(second, current) || string(current.Data) != "x" {
					t.Fatal("aggregate refusal changed its second target")
				}
			}
		})
	}
}

func TestCapturedCommandGuard(t *testing.T) {
	for _, name := range []string{"baseline", "tuple", "cwd link"} {
		t.Run(name, func(t *testing.T) {
			storage, history, change, request := capturedChangeFixture(t, false)
			command := runner.Record{ID: request.action, Session: request.writer, Generation: request.generation, Directory: filepath.Dir(change.target), Environment: []string{}, Command: ": > notes"}
			history, identity, err := prepareCapturedCommand(t.Context(), history, command, 1, 1024, 16)
			if err != nil {
				t.Fatal(err)
			}
			if err := storage.SaveFileHistory(history); err != nil {
				t.Fatal(err)
			}
			switch name {
			case "baseline":
				if err := os.WriteFile(change.target, []byte("external\n"), 0o640); err != nil {
					t.Fatal(err)
				}
			case "tuple":
				command.Command = ": > other"
			case "cwd link":
				link := filepath.Join(t.TempDir(), "cwd")
				if err := os.Symlink(command.Directory, link); err != nil {
					t.Fatal(err)
				}
				command.Directory = link
			}
			if err := guardCapturedCommand(history, identity, command); err == nil {
				t.Fatal("stale command capture authorized launch")
			}
			saved, err := storage.FileHistory(history.Root)
			if err != nil || !reflect.DeepEqual(history, saved) || saved.Records[0].Status != "pending" {
				t.Fatal("guard modified pending authority")
			}
		})
	}
}

func TestCommandCaptureRedactsBeforeClipping(t *testing.T) {
	storage, history, change, request := capturedChangeFixture(t, true)
	command := runner.Record{ID: request.action, Session: request.writer, Generation: request.generation, Directory: filepath.Dir(change.target), Environment: []string{}, Command: ": > notes"}
	history, identity, err := prepareCapturedCommand(t.Context(), history, command, 1, session.MaxHistoryBytes, 16)
	if err != nil {
		t.Fatal(err)
	}
	if err := storage.SaveFileHistory(history); err != nil {
		t.Fatal(err)
	}
	secret := "PRIVATE-FIRST\n" + strings.Repeat("private-tail", 40)
	text := strings.Repeat("public\n", (diffKept-100)/8) + secret + "\n" + strings.Repeat("more\n", 100)
	raw, _, _ := diff.Unified("", text, 3)
	start := strings.Index(raw, "PRIVATE-FIRST")
	if start < 0 || start >= diffKept || start+len(secret) <= diffKept || start+strings.Index(raw[start:], "\n") >= diffKept {
		t.Fatal("private fixture does not straddle the retained newline boundary")
	}
	values := variables.NewSnapshot([]variables.Entry{{Name: "TOKEN", Value: secret}}, nil)
	if err := os.WriteFile(change.target, []byte(text), 0o640); err != nil {
		t.Fatal(err)
	}
	observed, err := observeCapturedCommand(history, identity, true, values)
	if err != nil || observed.err != nil || len(observed.writes) != 1 {
		t.Fatalf("private output observation: %v, %v", err, observed.err)
	}
	write := observed.writes[0]
	if strings.Contains(write.unified, "PRIVATE-FIRST") || strings.Contains(write.unified, "private-tail") || !strings.Contains(write.unified, "wraith::TOKEN") || len(write.unified) > diffKept+64 || write.added != strings.Count(text, "\n") || write.removed != 0 || len(write.before) != 0 {
		t.Fatal("private output leaked through diff construction or clipping, or changed actual counts")
	}
}
