package fsutil

import (
	"errors"
	"io"
	"os"
	"path/filepath"
)

// Atomic writes a private temporary file, then replaces and syncs the destination.
func Atomic(path string, write func(io.Writer) error) (err error) {
	return install(path, 0o600, 0o700, write)
}

// Replace atomically replaces a file that others may read, such as one of a project: the file gets mode, and a
// missing directory above it is made for others to enter.
func Replace(path string, data []byte, mode os.FileMode) error {
	return install(path, mode, 0o755, func(w io.Writer) error {
		_, err := w.Write(data)
		return err
	})
}

// install writes a temporary file beside the destination, then replaces and syncs the destination.
func install(path string, mode, above os.FileMode, write func(io.Writer) error) (err error) {
	if err = os.MkdirAll(filepath.Dir(path), above); err != nil {
		return err
	}

	f, err := os.CreateTemp(filepath.Dir(path), ".pending-*")
	if err != nil {
		return err
	}
	defer func() {
		_ = f.Close()
		_ = os.Remove(f.Name())
	}()

	if err = f.Chmod(mode); err != nil {
		return err
	}

	if err = write(f); err != nil {
		return err
	}
	if err = f.Sync(); err != nil {
		return err
	}
	if err = f.Close(); err != nil {
		return err
	}

	if err = os.Rename(f.Name(), path); err != nil {
		return err
	}

	d, err := os.Open(filepath.Dir(path))
	if err != nil {
		return err
	}
	defer d.Close()
	return d.Sync()
}

// Bytes atomically replaces a file with the supplied bytes.
func Bytes(path string, data []byte) error {
	return Atomic(path, func(w io.Writer) error {
		_, err := w.Write(data)
		return err
	})
}

// ErrTooLarge is returned for a file larger than its reader takes.
var ErrTooLarge = errors.New("file exceeds size limit")

// ReadLimit reads a file and rejects content larger than limit.
func ReadLimit(path string, limit int64) ([]byte, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()

	b, err := io.ReadAll(io.LimitReader(f, limit+1))
	if err != nil {
		return nil, err
	}
	if int64(len(b)) > limit {
		return nil, ErrTooLarge
	}
	return b, nil
}
