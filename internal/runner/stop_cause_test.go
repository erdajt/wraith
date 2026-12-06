package runner

import (
	"context"
	"io"
	"testing"
	"time"

	"github.com/erdajt/wraith/internal/session"
)

// awaitJob waits until the manager's only job satisfies ready and returns its record.
func awaitJob(t *testing.T, m *Manager, ready func(Record) bool) Record {
	t.Helper()
	deadline := time.NewTimer(5 * time.Second)
	defer deadline.Stop()

	for {
		for _, job := range m.Snapshot() {
			if ready(job.Record) {
				return job.Record
			}
		}

		select {
		case <-m.Updates:
		case <-deadline.C:
			t.Fatal("job never reached the expected state")
		}
	}
}

func TestStoppedJobRecordsWhoStoppedIt(t *testing.T) {
	t.Parallel()
	for _, cause := range []string{"user", "model", "decline", "quit"} {
		t.Run(cause, func(t *testing.T) {
			t.Parallel()
			history := History{Root: t.TempDir()}
			m := NewManager(history, 1)
			t.Cleanup(m.Close)
			record := Record{ID: session.ID(), Session: "chat", Generation: "turn", AgentRequested: true, Shell: "/bin/sh", Command: "sleep 30"}
			if err := m.Start(t.Context(), record, time.Minute); err != nil {
				t.Fatal(err)
			}
			awaitJob(t, m, func(r Record) bool { return r.Status == "running" })

			switch cause {
			case "decline":
				m.CancelTurn("chat", "turn")
			case "quit":
				m.Close()
			default:
				if !m.Stop(record.ID, cause) {
					t.Fatal("running job was not stopped")
				}
			}

			got := awaitJob(t, m, func(r Record) bool { return !r.Finished.IsZero() })
			if got.Status != "cancelled" || got.StopCause != cause {
				t.Fatalf("stopped job recorded status %q by %q", got.Status, got.StopCause)
			}
			saved, err := history.Load(record.ID)
			if err != nil || saved.StopCause != cause {
				t.Fatalf("saved record lost its stop cause: %q %v", saved.StopCause, err)
			}
			if m.Stop(record.ID, "user") {
				t.Fatal("a finished job was stopped again")
			}
		})
	}
}

func TestDeadlineIsNotRecordedAsAStop(t *testing.T) {
	t.Parallel()
	m := NewManager(History{Root: t.TempDir()}, 1)
	t.Cleanup(m.Close)
	if err := m.Start(t.Context(), Record{ID: session.ID(), Shell: "/bin/sh", Command: "sleep 30"}, 50*time.Millisecond); err != nil {
		t.Fatal(err)
	}

	got := awaitJob(t, m, func(r Record) bool { return !r.Finished.IsZero() })
	if got.Status != "timed_out" || got.StopCause != "" {
		t.Fatalf("deadline recorded status %q by %q", got.Status, got.StopCause)
	}
}

// TestCleanReturnBeforeAStopKeepsItsOutcome settles a process that had already returned when the stop landed.
// a cooperative task has no exit status of its own, so a quiet return after a stop is still a stop.
func TestCleanReturnBeforeAStopKeepsItsOutcome(t *testing.T) {
	t.Parallel()
	history := History{Root: t.TempDir()}
	stopped, stop := context.WithCancelCause(t.Context())
	stop(stopCause("model"))

	record, live, err := history.prepare(Record{ID: session.ID(), Shell: "/bin/sh", Command: "true"})
	if err != nil {
		t.Fatal(err)
	}
	defer live.close()
	got, err := history.finish(stopped, record, live, &capture{}, 0, nil)
	if err != nil || got.Status != "completed" || got.StopCause != "" || got.Error != "" {
		t.Fatalf("clean exit was relabelled: %q by %q, %v", got.Status, got.StopCause, err)
	}

	m := NewManager(history, 1)
	t.Cleanup(m.Close)
	entered := make(chan struct{})
	task := Record{ID: session.ID(), Command: "extension task"}
	err = m.StartTask(t.Context(), task, time.Minute, func(ctx context.Context, _ io.Writer) error {
		close(entered)
		<-ctx.Done()
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	<-entered
	m.Stop(task.ID, "user")
	if got := awaitJob(t, m, func(r Record) bool { return !r.Finished.IsZero() }); got.Status != "cancelled" || got.StopCause != "user" {
		t.Fatalf("stopped task recorded status %q by %q", got.Status, got.StopCause)
	}
}
