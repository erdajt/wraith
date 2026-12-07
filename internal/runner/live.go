package runner

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/erdajt/wraith/internal/fsutil"
	"golang.org/x/sys/unix"
)

type liveRun struct {
	directory    string
	lock, prefix *os.File
}

// openLive creates and locks a recovery journal before publishing its command id.
func (h History) openLive(record Record) (*liveRun, error) {
	if !validID.MatchString(record.ID) {
		return nil, errors.New("invalid command id")
	}

	parent := filepath.Join(h.Root, "live")
	if err := os.MkdirAll(parent, 0700); err != nil {
		return nil, err
	}

	directory, err := os.MkdirTemp(parent, ".starting-")
	if err != nil {
		return nil, err
	}

	published := false
	defer func() {
		if !published {
			_ = os.RemoveAll(directory)
		}
	}()

	lock, err := os.OpenFile(filepath.Join(directory, "owner.lock"), os.O_CREATE|os.O_RDWR, 0600)
	if err != nil {
		return nil, err
	}
	live := &liveRun{directory: directory, lock: lock}
	if err = unix.Flock(int(lock.Fd()), unix.LOCK_EX|unix.LOCK_NB); err != nil {
		lock.Close()
		return nil, errors.New("command is owned by another process")
	}

	live.prefix, err = os.OpenFile(filepath.Join(directory, "prefix"), os.O_CREATE|os.O_RDWR|os.O_TRUNC, 0600)
	if err != nil {
		live.close()
		return nil, err
	}

	if err = live.checkpoint(record, &capture{}); err != nil {
		live.close()
		return nil, err
	}

	destination := filepath.Join(parent, record.ID)
	if err = unix.Renameat2(unix.AT_FDCWD, directory, unix.AT_FDCWD, destination, unix.RENAME_NOREPLACE); err != nil {
		live.close()
		return nil, err
	}
	published = true
	live.directory = destination

	// the output file is a second name for the journal's prefix, so it stays readable after the journal is removed.
	// it is made once the id is this journal's own. a filesystem that refuses the link only loses the convenience
	// of a path, output the user hid gets no path at all, and a leftover file under this id is never kept,
	// because it would be advertised with another run's content.
	path := h.OutputPath(record.ID)
	_ = os.Remove(path)
	if !record.OutputHidden && os.MkdirAll(filepath.Dir(path), 0700) == nil {
		_ = os.Link(filepath.Join(destination, "prefix"), path)
	}
	parentFile, err := os.Open(parent)
	if err == nil {
		err = parentFile.Sync()
		parentFile.Close()
	}
	if err != nil {
		live.close()
		return nil, err
	}
	return live, nil
}

// checkpoint syncs the captured prefix and atomically saves recovery metadata.
func (l *liveRun) checkpoint(record Record, output *capture) error {
	output.mu.Lock()
	defer output.mu.Unlock()

	record.Output = ""
	record.Tail, record.Observed = output.tail, output.observed
	record.Captured = output.text.Len()
	record.TailOffset, record.TailLine = output.observed-int64(len(output.tail)), output.tailLine+1
	record.Truncated = output.truncated

	if err := l.prefix.Sync(); err != nil {
		return err
	}

	data, err := json.Marshal(record)
	if err != nil {
		return err
	}
	return fsutil.Bytes(filepath.Join(l.directory, "record.json"), data)
}

// completeOutput finishes the output file once its record is saved, so the file never ends without saying why.
// a capture that overflowed gets one marker line and the retained tail; an interrupted run gets a closing line.
// it runs only after the save, so recovery never reads past the captured prefix.
func completeOutput(file *os.File, record Record) {
	text := ""
	if omitted, tail := record.TailOffset-int64(record.Captured), record.Tail; record.Truncated && tail != "" {
		if omitted > 0 {
			text = fmt.Sprintf("\n[wraith: %d bytes omitted here; the retained tail follows]\n", omitted) + tail
		} else if -omitted < int64(len(tail)) {
			// the tail starts inside the prefix, so only the bytes the prefix lacks are added.
			text = tail[-omitted:]
		}
	}
	if record.Status == "interrupted" {
		text += "\n[wraith: the process ended without a final result; later output was not retained]\n"
	}
	if text == "" {
		return
	}
	if _, err := file.WriteString(text); err == nil {
		_ = file.Sync()
	}
}

// finishOutput completes the output file of a journal that is being recovered.
// a file that can no longer be written keeps its record and only goes without its closing lines.
func finishOutput(directory string, record Record) {
	file, err := os.OpenFile(filepath.Join(directory, "prefix"), os.O_WRONLY|os.O_APPEND, 0)
	if err != nil {
		return
	}
	defer file.Close()
	completeOutput(file, record)
}

// close closes the prefix file and releases the journal's ownership lock.
func (l *liveRun) close() {
	if l.prefix != nil {
		l.prefix.Close()
	}
	if l.lock != nil {
		_ = unix.Flock(int(l.lock.Fd()), unix.LOCK_UN)
		l.lock.Close()
	}
}

// Recover archives abandoned command journals while skipping records still owned by a process.
func (h History) Recover() ([]Record, error) {
	paths, err := filepath.Glob(filepath.Join(h.Root, "live", "*"))
	if err != nil {
		return nil, err
	}

	var recovered []Record
	var failed error
	for _, directory := range paths {
		id := filepath.Base(directory)
		if !validID.MatchString(id) {
			continue
		}

		// one damaged journal must not hold back the others, so every journal is tried and the errors are joined.
		record, err := h.recoverRun(directory, id)
		failed = errors.Join(failed, err)
		if record != nil {
			recovered = append(recovered, *record)
		}
	}

	return recovered, failed
}

// recoverRun recovers one unlocked journal, marking unfinished work as interrupted.
func (h History) recoverRun(directory, id string) (*Record, error) {
	lock, err := os.OpenFile(filepath.Join(directory, "owner.lock"), os.O_RDWR, 0600)
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	defer lock.Close()

	if err = unix.Flock(int(lock.Fd()), unix.LOCK_EX|unix.LOCK_NB); err != nil {
		if errors.Is(err, unix.EWOULDBLOCK) {
			return nil, nil
		}
		return nil, err
	}
	defer unix.Flock(int(lock.Fd()), unix.LOCK_UN)

	if saved, err := h.Load(id); err == nil && !saved.Finished.IsZero() {
		// the record was saved but the process may have ended before the output file was finished.
		if info, err := os.Stat(filepath.Join(directory, "prefix")); err == nil && info.Size() == int64(len(saved.Output)) {
			saved.Captured = len(saved.Output)
			finishOutput(directory, saved)
		}
		return nil, os.RemoveAll(directory)
	}

	data, err := fsutil.ReadLimit(filepath.Join(directory, "record.json"), 8<<20)
	if errors.Is(err, os.ErrNotExist) {
		return nil, os.RemoveAll(directory)
	}
	if err != nil {
		return nil, err
	}

	var record Record
	if err = json.Unmarshal(data, &record); err != nil || record.ID != id || record.validateLimits() != nil {
		return nil, fmt.Errorf("invalid recovery record for command %s", id)
	}

	limit := record.CaptureLimit
	if limit == 0 {
		limit = OutputLimit
	}
	if record.Captured < 0 || record.Captured > limit {
		return nil, fmt.Errorf("invalid recovery record for command %s", id)
	}
	// the prefix has a public name, so it may have been cut, extended or made read-only from outside.
	// only the checkpointed bytes are read, and a short file is recovered as far as it goes.
	file, err := os.Open(filepath.Join(directory, "prefix"))
	if err != nil {
		return nil, err
	}
	prefix, err := io.ReadAll(io.LimitReader(file, int64(record.Captured)))
	file.Close()
	if err != nil {
		return nil, err
	}
	short := len(prefix) < record.Captured
	record.Output, record.Captured = string(prefix), len(prefix)

	if record.Finished.IsZero() {
		record.Status, record.ExitCode, record.Finished = "interrupted", -1, time.Now().UTC()
		record.Error = "process ended without a final result; retained output may be incomplete"
	} else if record.Status != "completed" && record.Status != "failed" && record.Status != "cancelled" && record.Status != "timed_out" {
		return nil, fmt.Errorf("invalid terminal recovery state for command %s", id)
	}

	if short {
		record.Error = strings.TrimPrefix(record.Error+"; retained output was shortened outside wraith", "; ")
	}

	if err = h.Save(record); err != nil {
		return nil, err
	}
	if !short {
		finishOutput(directory, record)
	}
	if err = os.RemoveAll(directory); err != nil {
		return &record, err
	}
	return &record, nil
}
