package fsutil

import (
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
)

// Atomic writes a private temporary file, then replaces and syncs the destination.
func Atomic(path string, write func(io.Writer) error) (err error) {
	if err = os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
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

	if err = f.Chmod(0o600); err != nil {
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

// Linked replaces a file as Bytes does. where path is a link, the file it leads to is written and the link stays; one
// that leads into a folder that is not there is an error.
func Linked(path string, data []byte) error {
	link := path
	for range 40 {
		info, err := os.Lstat(path)
		if err != nil || info.Mode()&os.ModeSymlink == 0 {
			return Bytes(path, data)
		}

		target, err := os.Readlink(path)
		if err != nil {
			return err
		}
		folder, err := filepath.EvalSymlinks(filepath.Dir(path))
		if err != nil {
			return err
		}
		if path = target; !filepath.IsAbs(target) {
			path = filepath.Join(folder, target)
		}
		if _, err := os.Stat(filepath.Dir(path)); err != nil {
			return fmt.Errorf("%s is a link to %s: %w", link, path, err)
		}
	}
	return fmt.Errorf("%s: too many links", link)
}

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
