package runner

import (
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/erdajt/wraith/internal/session"
)

func TestOutputFileIsReadableWhileRunningAndKeptAfterwards(t *testing.T) {
	t.Parallel()
	history := History{Root: t.TempDir()}
	m := NewManager(history, 1)
	t.Cleanup(m.Close)
	record := Record{ID: session.ID(), Shell: "/bin/sh", Command: "printf 'first line\\n'; sleep 30"}
	if err := m.Start(t.Context(), record, time.Minute); err != nil {
		t.Fatal(err)
	}
	awaitJob(t, m, func(r Record) bool { return strings.Contains(r.Output, "first line") })

	path := history.OutputPath(record.ID)
	if path != filepath.Join(history.Root, "output", record.ID+".log") {
		t.Fatalf("output path: %s", path)
	}
	if data, err := os.ReadFile(path); err != nil || string(data) != "first line\n" {
		t.Fatalf("running job's output file: %q %v", data, err)
	}
	file, err := os.Stat(path)
	directory, dirErr := os.Stat(filepath.Dir(path))
	if err != nil || dirErr != nil || file.Mode().Perm() != 0600 || directory.Mode().Perm() != 0700 {
		t.Fatalf("output file is not private: %v %v", file, directory)
	}

	m.Stop(record.ID, "user")
	awaitJob(t, m, func(r Record) bool { return !r.Finished.IsZero() })
	if data, err := os.ReadFile(path); err != nil || string(data) != "first line\n" {
		t.Fatalf("finished job's output file: %q %v", data, err)
	}
	if _, err := os.Stat(filepath.Join(history.Root, "live", record.ID)); !os.IsNotExist(err) {
		t.Fatal("journal was kept with the output file")
	}
}

// TestOutputFileEndsWithTheRetainedTailWhenCaptureOverflowed keeps prefix offsets byte-true and marks the gap once.
func TestOutputFileEndsWithTheRetainedTailWhenCaptureOverflowed(t *testing.T) {
	t.Parallel()
	history := History{Root: t.TempDir()}
	for _, test := range []struct {
		name    string
		bytes   int
		omitted string
	}{{"gap", 200000, "[wraith: 130376 bytes omitted here; the retained tail follows]"}, {"overlap", 66000, ""}} {
		t.Run(test.name, func(t *testing.T) {
			command := "head -c " + strconv.Itoa(test.bytes) + " /dev/zero | tr '\\0' x; printf 'THE END\\n'"
			record, err := history.Run(t.Context(), Record{ID: session.ID(), Shell: "/bin/sh", Command: command, CaptureLimit: 64 << 10, TailLimit: 4 << 10}, nil)
			if err != nil || !record.Truncated {
				t.Fatalf("capture did not overflow: %+v %v", record.Status, err)
			}
			data, err := os.ReadFile(history.OutputPath(record.ID))
			if err != nil {
				t.Fatal(err)
			}
			text := string(data)
			if text[:64<<10] != record.Output || !strings.HasSuffix(text, "THE END\n") {
				t.Fatal("output file lost its prefix or its end")
			}
			if test.omitted == "" {
				if strings.Contains(text, "[wraith:") || len(text) != test.bytes+len("THE END\n") {
					t.Fatalf("overlapping tail was not joined exactly: %d bytes", len(text))
				}
				return
			}
			if strings.Count(text, "[wraith:") != 1 || !strings.Contains(text, "\n"+test.omitted+"\n") || !strings.HasSuffix(text, record.Tail) {
				t.Fatal("gap marker or retained tail missing")
			}
		})
	}
}

func TestOutputFileSurvivesRecoveryOfAnInterruptedRun(t *testing.T) {
	t.Parallel()
	history := History{Root: t.TempDir()}
	record := Record{ID: session.ID(), Session: session.ID(), Command: "never rerun", Status: "running", Started: time.Now()}
	live, err := history.openLive(record)
	if err != nil {
		t.Fatal(err)
	}
	output := &capture{sink: live.prefix}
	_, _ = output.Write([]byte("saved output\n"))
	if err = live.checkpoint(record, output); err != nil {
		t.Fatal(err)
	}
	live.close()

	recovered, err := history.Recover()
	if err != nil || len(recovered) != 1 || recovered[0].Status != "interrupted" {
		t.Fatalf("bad recovery: %+v %v", recovered, err)
	}
	if data, err := os.ReadFile(history.OutputPath(record.ID)); err != nil || string(data) != "saved output\n" {
		t.Fatalf("interrupted run lost its output file: %q %v", data, err)
	}
}

func TestFailedPreparationLeavesNoOutputFile(t *testing.T) {
	t.Parallel()
	history := History{Root: t.TempDir()}
	record := Record{ID: session.ID(), Command: "true"}
	first, err := history.openLive(record)
	if err != nil {
		t.Fatal(err)
	}
	defer first.close()

	other := Record{ID: session.ID(), Command: "true", CaptureLimit: 1}
	if _, _, err := history.prepare(other); err == nil {
		t.Fatal("invalid limits were accepted")
	}
	if _, err := os.Stat(history.OutputPath(other.ID)); !os.IsNotExist(err) {
		t.Fatal("a job that never started left an output file")
	}
	if _, err := history.openLive(record); err == nil {
		t.Fatal("a second journal took over a published id")
	}
	if data, err := os.ReadFile(history.OutputPath(record.ID)); err != nil || len(data) != 0 {
		t.Fatalf("a refused duplicate disturbed the first job's output file: %q %v", data, err)
	}
}
