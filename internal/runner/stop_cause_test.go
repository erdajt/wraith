package runner

import (
	"context"
	"errors"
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
				m.CancelTurn("chat", "turn", "decline", func(string) bool { return true })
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

func TestStopAfterTheDeadlineStaysTimedOut(t *testing.T) {
	t.Parallel()
	history := History{Root: t.TempDir()}
	expired, expire := context.WithTimeout(t.Context(), time.Nanosecond)
	defer expire()
	<-expired.Done()
	stopped, stop := context.WithCancelCause(expired)
	stop(stopCause("user"))

	record, live, err := history.prepare(Record{ID: session.ID(), Shell: "/bin/sh", Command: "sleep 30"})
	if err != nil {
		t.Fatal(err)
	}
	defer live.close()
	got, err := history.finish(stopped, record, live, &capture{}, -1, context.DeadlineExceeded, false)
	if err != nil || got.Status != "timed_out" || got.StopCause != "" {
		t.Fatalf("a stop after the deadline relabelled it: %q by %q, %v", got.Status, got.StopCause, err)
	}
}

// TestWorkThatEndedByItselfKeepsItsOutcome settles work that had already ended when a stop landed.
// a process keeps its own exit status, zero or not, and a task that returned nil had finished.
func TestWorkThatEndedByItselfKeepsItsOutcome(t *testing.T) {
	t.Parallel()
	history := History{Root: t.TempDir()}
	stopped, stop := context.WithCancelCause(t.Context())
	stop(stopCause("model"))

	for _, test := range []struct {
		command, status string
		exit            int
	}{{"true", "completed", 0}, {"exit 3", "failed", 3}} {
		got, err := history.Run(stopped, Record{ID: session.ID(), Shell: "/bin/sh", Command: test.command}, nil)
		if got.Status == "cancelled" && got.ExitCode == -1 {
			// the stopped context can refuse to start the process at all, which is a real stop.
			continue
		}
		if err != nil || got.Status != test.status || got.ExitCode != test.exit || got.StopCause != "" {
			t.Fatalf("%q was relabelled: %q exit %d by %q, %v", test.command, got.Status, got.ExitCode, got.StopCause, err)
		}
	}

	record, live, err := history.prepare(Record{ID: session.ID(), Shell: "/bin/sh", Command: "exit 3"})
	if err != nil {
		t.Fatal(err)
	}
	defer live.close()
	if got, err := history.finish(stopped, record, live, &capture{}, 3, errors.New("exit status 3"), true); err != nil || got.Status != "failed" || got.StopCause != "" {
		t.Fatalf("a failure of its own was relabelled: %q by %q, %v", got.Status, got.StopCause, err)
	}

	m := NewManager(history, 2)
	t.Cleanup(m.Close)
	for _, test := range []struct {
		status, cause string
		result        error
	}{{"completed", "", nil}, {"cancelled", "user", context.Canceled}} {
		entered := make(chan struct{})
		task := Record{ID: session.ID(), Command: "extension task"}
		err := m.StartTask(t.Context(), task, time.Minute, func(ctx context.Context, _ io.Writer) error {
			close(entered)
			<-ctx.Done()
			return test.result
		})
		if err != nil {
			t.Fatal(err)
		}
		<-entered
		m.Stop(task.ID, "user")
		got := awaitJob(t, m, func(r Record) bool { return r.ID == task.ID && !r.Finished.IsZero() })
		if got.Status != test.status || got.StopCause != test.cause {
			t.Fatalf("task returning %v recorded status %q by %q", test.result, got.Status, got.StopCause)
		}
	}
}
