package store

import (
	"compress/gzip"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"time"

	"github.com/erdajt/wraith/internal/fsutil"
	"github.com/erdajt/wraith/internal/session"
	"golang.org/x/sys/unix"
)

const maxSession = 64 << 20

var validID = regexp.MustCompile(`^[a-f0-9]{24}$`)

// ValidID reports whether a text can be the id of a saved conversation.
func ValidID(id string) bool { return validID.MatchString(id) }

var validArchive = regexp.MustCompile(`^[a-f0-9]{24}-[a-f0-9]{24}\.json\.gz$`)

type Store struct{ Root string }

// Lock takes an exclusive data-directory lock and returns its release function.
func (s Store) Lock() (func(), error) {
	if err := os.MkdirAll(s.Root, 0o700); err != nil {
		return nil, err
	}

	f, err := os.OpenFile(filepath.Join(s.Root, ".lock"), os.O_CREATE|os.O_RDWR, 0o600)
	if err != nil {
		return nil, err
	}
	if err = unix.Flock(int(f.Fd()), unix.LOCK_EX|unix.LOCK_NB); err != nil {
		_ = f.Close()
		return nil, errors.New("another wraith process owns this data directory")
	}

	return func() {
		_ = unix.Flock(int(f.Fd()), unix.LOCK_UN)
		_ = f.Close()
	}, nil
}

// Save validates the session id and saves a compressed session with an updated timestamp. a conversation still
// stored in an earlier format is copied to sessions/v1 first, and is not replaced when that fails.
func (s Store) Save(v session.Session) error {
	if !validID.MatchString(v.ID) {
		return errors.New("invalid session id")
	}
	if !validHistoryReference(v) {
		return errors.New("invalid session file history reference")
	}

	if err := s.keepOriginal(v.ID); err != nil {
		return fmt.Errorf("keep the original conversation: %w", err)
	}
	v.Version, v.Updated = session.Format, time.Now().UTC()
	return compressed(filepath.Join(s.Root, "sessions", v.ID+".json.gz"), v)
}

// Forget removes a saved session with the copies of its earlier format, and is content when there was none.
func (s Store) Forget(id string) error {
	if !validID.MatchString(id) {
		return errors.New("invalid session id")
	}
	paths, err := filepath.Glob(filepath.Join(s.Root, "sessions", "v1", id+"*.json.gz"))
	if err != nil {
		return err
	}
	for _, path := range append(paths, filepath.Join(s.Root, "sessions", id+".json.gz")) {
		if err := os.Remove(path); err != nil && !errors.Is(err, os.ErrNotExist) {
			return err
		}
	}
	return nil
}

// Load loads a session and verifies its id against the requested filename.
func (s Store) Load(id string) (session.Session, error) {
	return s.LoadContext(context.Background(), id)
}

// SessionInfo identifies a saved root while its reference is prepared off the event loop.
func (s Store) SessionInfo(id string) (os.FileInfo, error) {
	if !validID.MatchString(id) {
		return nil, errors.New("invalid session id")
	}
	info, err := os.Stat(filepath.Join(s.Root, "sessions", id+".json.gz"))
	if err != nil {
		return nil, err
	}
	if !info.Mode().IsRegular() {
		return nil, errors.New("stored session is not a regular file")
	}
	return info, nil
}

// LoadContext bounds and cancels query reads without changing the saved session format.
func (s Store) LoadContext(ctx context.Context, id string) (session.Session, error) {
	return s.LoadBounded(ctx, id, maxSession)
}

// LoadBounded applies a smaller source budget to catalog queries.
func (s Store) LoadBounded(ctx context.Context, id string, limit int64) (session.Session, error) {
	if limit < 1 || limit > maxSession {
		return session.Session{}, errors.New("invalid session source limit")
	}
	if !validID.MatchString(id) {
		return session.Session{}, errors.New("invalid session id")
	}

	v, err := readContext(ctx, filepath.Join(s.Root, "sessions", id+".json.gz"), limit)
	if err == nil && v.ID != id {
		return v, errors.New("session id does not match file")
	}
	return v, err
}

// Archive writes a compressed snapshot under a new archive name.
func (s Store) Archive(v session.Session) (string, error) {
	if !validID.MatchString(v.ID) {
		return "", errors.New("invalid session id")
	}
	if !validHistoryReference(v) {
		return "", errors.New("invalid session file history reference")
	}

	v.Version = session.Format
	name := v.ID + "-" + session.ID() + ".json.gz"
	return name, compressed(filepath.Join(s.Root, "archives", name), v)
}

// ReadArchive validates an archive name before loading its session.
func (s Store) ReadArchive(name string) (session.Session, error) {
	if !validArchive.MatchString(name) {
		return session.Session{}, errors.New("invalid archive name")
	}

	return read(filepath.Join(s.Root, "archives", name))
}

// List returns readable sessions by update time and joins errors for unreadable files.
func (s Store) List() ([]session.Session, error) {
	paths, err := filepath.Glob(filepath.Join(s.Root, "sessions", "*.json.gz"))
	if err != nil {
		return nil, err
	}

	var out []session.Session
	var problems []error
	for _, p := range paths {
		v, e := s.Load(strings.TrimSuffix(filepath.Base(p), ".json.gz"))
		if e != nil {
			problems = append(problems, fmt.Errorf("%s: %w", filepath.Base(p), e))
			continue
		}
		out = append(out, v)
	}

	sort.Slice(out, func(i, j int) bool { return out[i].Updated.After(out[j].Updated) })
	return out, errors.Join(problems...)
}

// compressed atomically writes bounded data as compressed json.
func compressed(path string, v any) error {
	return fsutil.Atomic(path, func(w io.Writer) error {
		z := gzip.NewWriter(w)
		if err := json.NewEncoder(&boundedWriter{writer: z, remaining: maxSession}).Encode(v); err != nil {
			_ = z.Close()
			return err
		}
		return z.Close()
	})
}

type boundedWriter struct {
	writer    io.Writer
	remaining int64
}

// Write bounds the encoded bytes before compression, including the json newline.
func (w *boundedWriter) Write(p []byte) (int, error) {
	if int64(len(p)) > w.remaining {
		return 0, errors.New("encoded data exceeds storage limit")
	}

	n, err := w.writer.Write(p)
	w.remaining -= int64(n)
	return n, err
}

// read loads a session with a decompression limit and validates its format.
func read(path string) (session.Session, error) {
	return readContext(context.Background(), path, maxSession)
}

// readContext validates the session format after a bounded compressed read and brings an earlier one up to date.
func readContext(ctx context.Context, path string, limit int64) (session.Session, error) {
	var v session.Session
	b, err := readCompressed(ctx, path, limit)
	if err != nil {
		return v, err
	}
	if err = json.Unmarshal(b, &v); err != nil {
		return v, err
	}
	if v.Version != 1 && v.Version != session.Format || !validID.MatchString(v.ID) || !validHistoryReference(v) {
		return v, errors.New("invalid session format")
	}
	if v.Version == 1 {
		upgrade(&v)
	}
	return v, ctx.Err()
}

// validHistoryReference keeps a private history attached to its original root.
func validHistoryReference(v session.Session) bool {
	root := v.ID
	if v.Parent != "" {
		root = v.Parent
	}
	return v.FileHistory == "" || validID.MatchString(v.FileHistory) && v.FileHistory == root
}

// openStored opens a stored file without waiting on one that is not regular.
func openStored(path string) (*os.File, error) {
	f, err := os.OpenFile(path, os.O_RDONLY|unix.O_NONBLOCK, 0)
	if err != nil {
		return nil, err
	}
	info, err := f.Stat()
	if err == nil && !info.Mode().IsRegular() {
		err = errors.New("stored data is not a regular file")
	}
	if err != nil {
		_ = f.Close()
		return nil, err
	}
	return f, nil
}

// readCompressed rejects special files and checks cancellation between decompression reads.
func readCompressed(ctx context.Context, path string, limit int64) ([]byte, error) {
	f, err := openStored(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()

	z, err := gzip.NewReader(sessionReader{ctx, f})
	if err != nil {
		return nil, err
	}
	defer z.Close()

	b, err := io.ReadAll(io.LimitReader(sessionReader{ctx, z}, limit+1))
	if err != nil {
		return nil, err
	}
	if int64(len(b)) > limit {
		return nil, errors.New("stored data exceeds decompression limit")
	}
	return b, ctx.Err()
}

type sessionReader struct {
	context context.Context
	reader  io.Reader
}

// Read checks cancellation before reading the next bounded source chunk.
func (r sessionReader) Read(p []byte) (int, error) {
	if err := r.context.Err(); err != nil {
		return 0, err
	}
	return r.reader.Read(p)
}
