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
	data, err := os.ReadFile(history.OutputPath(record.ID))
	if err != nil || !strings.HasPrefix(string(data), "saved output\n") || strings.Count(string(data), "[wraith: the process ended without a final result") != 1 {
		t.Fatalf("interrupted run's output file does not say how it ended: %q %v", data, err)
	}
}

// TestRecoveryCompletesTheOutputFileOfAnOverflowedCapture covers a run that outlived wraith after its capture filled.
func TestRecoveryCompletesTheOutputFileOfAnOverflowedCapture(t *testing.T) {
	t.Parallel()
	history := History{Root: t.TempDir()}
	record := Record{ID: session.ID(), Command: "never rerun", Status: "running", Started: time.Now(), CaptureLimit: 64 << 10, TailLimit: 4 << 10}
	live, err := history.openLive(record)
	if err != nil {
		t.Fatal(err)
	}
	output := &capture{sink: live.prefix, limit: record.CaptureLimit, tailLimit: record.TailLimit}
	_, _ = output.Write([]byte(strings.Repeat("x", 100000) + "LAST LINE\n"))
	if err = live.checkpoint(record, output); err != nil {
		t.Fatal(err)
	}
	live.close()

	if _, err = history.Recover(); err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(history.OutputPath(record.ID))
	text := string(data)
	if err != nil || strings.Count(text, "bytes omitted here") != 1 || !strings.Contains(text, "LAST LINE\n\n[wraith: the process ended") {
		t.Fatalf("recovered output file ends without its tail: %d bytes %v", len(text), err)
	}
}

// TestDamagedJournalDoesNotHoldBackRecovery covers an output file cut from outside and a journal that cannot be read.
func TestDamagedJournalDoesNotHoldBackRecovery(t *testing.T) {
	t.Parallel()
	history := History{Root: t.TempDir()}
	var ids []string
	for range 3 {
		record := Record{ID: session.ID(), Command: "never rerun", Status: "running", Started: time.Now()}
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
		ids = append(ids, record.ID)
	}
	if err := os.Truncate(history.OutputPath(ids[0]), 5); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(history.Root, "live", ids[1], "record.json"), []byte("{"), 0600); err != nil {
		t.Fatal(err)
	}

	recovered, err := history.Recover()
	if err == nil || len(recovered) != 2 {
		t.Fatalf("one damaged journal held back the others: %d recovered, %v", len(recovered), err)
	}
	cut, err := history.Load(ids[0])
	if err != nil || cut.Output != "saved" || cut.Captured != 5 || !strings.Contains(cut.Error, "shortened outside wraith") {
		t.Fatalf("shortened output was not recovered as far as it goes: %+v %v", cut, err)
	}
	if whole, err := history.Load(ids[2]); err != nil || whole.Output != "saved output\n" {
		t.Fatalf("an intact journal was not recovered: %v", err)
	}
	if _, err := history.Recover(); err == nil {
		t.Fatal("the unreadable journal was dropped without a report")
	}
}

func TestHiddenOutputGetsNoFile(t *testing.T) {
	t.Parallel()
	history := History{Root: t.TempDir()}
	record, err := history.Run(t.Context(), Record{ID: session.ID(), Shell: "/bin/sh", Command: "printf private", OutputHidden: true}, nil)
	if err != nil || record.Output != "private" {
		t.Fatalf("hidden run: %+v %v", record.Status, err)
	}
	if _, err := os.Stat(history.OutputPath(record.ID)); !os.IsNotExist(err) {
		t.Fatal("hidden output was given a file")
	}
}

func TestLeftoverOutputFileIsReplaced(t *testing.T) {
	t.Parallel()
	history := History{Root: t.TempDir()}
	id := session.ID()
	if err := os.MkdirAll(filepath.Dir(history.OutputPath(id)), 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(history.OutputPath(id), []byte("another run"), 0600); err != nil {
		t.Fatal(err)
	}
	if _, err := history.Run(t.Context(), Record{ID: id, Shell: "/bin/sh", Command: "printf mine"}, nil); err != nil {
		t.Fatal(err)
	}
	if data, err := os.ReadFile(history.OutputPath(id)); err != nil || string(data) != "mine" {
		t.Fatalf("a leftover file was advertised: %q %v", data, err)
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

// TestRecoveryNeedsNoWriteAccessToTheOutputFile recovers the record of a file the user made read-only.
func TestRecoveryNeedsNoWriteAccessToTheOutputFile(t *testing.T) {
	t.Parallel()
	if os.Geteuid() == 0 {
		t.Skip("permissions do not bind the superuser")
	}
	history := History{Root: t.TempDir()}
	record := Record{ID: session.ID(), Command: "never rerun", Status: "running", Started: time.Now()}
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
	if err = os.Chmod(history.OutputPath(record.ID), 0400); err != nil {
		t.Fatal(err)
	}

	recovered, err := history.Recover()
	if err != nil || len(recovered) != 1 || recovered[0].Output != "saved output\n" {
		t.Fatalf("a read-only output file blocked recovery: %+v %v", recovered, err)
	}
	if data, err := os.ReadFile(history.OutputPath(record.ID)); err != nil || string(data) != "saved output\n" {
		t.Fatalf("read-only file changed: %q %v", data, err)
	}
}

// TestRecoveryFinishesAFileWhoseRecordWasAlreadySaved covers a process that ended between the save and the last write.
func TestRecoveryFinishesAFileWhoseRecordWasAlreadySaved(t *testing.T) {
	t.Parallel()
	history := History{Root: t.TempDir()}
	record := Record{ID: session.ID(), Command: "never rerun", Status: "running", Started: time.Now(), CaptureLimit: 64 << 10, TailLimit: 4 << 10}
	live, err := history.openLive(record)
	if err != nil {
		t.Fatal(err)
	}
	output := &capture{sink: live.prefix, limit: record.CaptureLimit, tailLimit: record.TailLimit}
	_, _ = output.Write([]byte(strings.Repeat("x", 100000) + "LAST LINE\n"))
	if err = live.checkpoint(record, output); err != nil {
		t.Fatal(err)
	}
	saved := record
	saved.Status, saved.Finished, saved.Truncated = "completed", time.Now(), true
	saved.Output, saved.Tail, saved.TailOffset = output.text.String(), output.tail, output.observed-int64(len(output.tail))
	if err = history.Save(saved); err != nil {
		t.Fatal(err)
	}
	live.close()

	for range 2 {
		if _, err = history.Recover(); err != nil {
			t.Fatal(err)
		}
	}
	data, err := os.ReadFile(history.OutputPath(record.ID))
	if err != nil || strings.Count(string(data), "bytes omitted here") != 1 || !strings.HasSuffix(string(data), "LAST LINE\n") {
		t.Fatalf("a saved record's file was left without its tail: %d bytes %v", len(data), err)
	}
}
