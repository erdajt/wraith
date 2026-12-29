package ui

import (
	"bytes"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/erdajt/wraith/internal/session"
	"golang.org/x/sys/unix"
)

type fileMutation struct {
	written bool
	after   session.FileState
	err     error
}

type fileTarget struct {
	path      string
	directory *os.File
}

// pinnedFileImage observes a canonical target without following or creating its parent components.
func pinnedFileImage(path string) (session.FileImage, error) {
	directory, err := fileDirectory(filepath.Dir(path), false)
	if err != nil {
		return session.FileImage{}, err
	}
	target := fileTarget{path: path, directory: directory}
	image, err := target.image()
	return image, errors.Join(err, directory.Close())
}

// image observes the pinned leaf and verifies its parent is still at the canonical location.
func (p fileTarget) image() (session.FileImage, error) {
	image, err := session.ObserveFile(fmt.Sprintf("/proc/self/fd/%d/%s", p.directory.Fd(), filepath.Base(p.path)))
	return image, errors.Join(err, p.current())
}

// fileDirectory opens each canonical parent without following replacement links.
func fileDirectory(path string, create bool) (*os.File, error) {
	if !filepath.IsAbs(path) || filepath.Clean(path) != path {
		return nil, errors.New("file directory is not canonical")
	}

	flags := unix.O_RDONLY | unix.O_DIRECTORY | unix.O_NOFOLLOW | unix.O_CLOEXEC
	fd, err := unix.Open("/", flags, 0)
	if err != nil {
		return nil, err
	}
	directory := os.NewFile(uintptr(fd), "/")
	for _, part := range strings.Split(strings.TrimPrefix(path, "/"), "/") {
		if part == "" {
			continue
		}
		fd, err := unix.Openat(int(directory.Fd()), part, flags, 0)
		if errors.Is(err, unix.ENOENT) && create {
			err = unix.Mkdirat(int(directory.Fd()), part, 0o755)
			if err == nil || errors.Is(err, unix.EEXIST) {
				err = directory.Sync()
			}
			if err == nil {
				fd, err = unix.Openat(int(directory.Fd()), part, flags, 0)
			}
		}
		directory.Close()
		if err != nil {
			return nil, err
		}
		directory = os.NewFile(uintptr(fd), part)
	}
	return directory, nil
}

// current verifies that the canonical location still names the pinned directory.
func (p fileTarget) current() error {
	named, err := fileDirectory(filepath.Dir(p.path), false)
	if err != nil {
		return err
	}
	defer named.Close()

	expected, err := p.directory.Stat()
	if err != nil {
		return err
	}
	actual, err := named.Stat()
	if err != nil {
		return err
	}
	if !os.SameFile(expected, actual) {
		return errors.New("file directory changed before verification")
	}
	return nil
}

// replace keeps staging, validation, rename and cleanup in the same pinned directory.
func (p fileTarget) replace(before session.FileImage, data []byte, mode os.FileMode) fileMutation {
	if mode&^0o777 != 0 {
		return fileMutation{err: errors.New("file mode has unsupported permission bits")}
	}

	parent := fmt.Sprintf("/proc/self/fd/%d", p.directory.Fd())
	file, err := os.CreateTemp(parent, ".pending-*")
	if err != nil {
		return fileMutation{err: err}
	}
	temporary := filepath.Base(file.Name())
	defer func() {
		file.Close()
		if temporary != "" {
			unix.Unlinkat(int(p.directory.Fd()), temporary, 0)
		}
	}()

	if err := file.Chmod(mode); err != nil {
		return fileMutation{err: err}
	}
	if _, err := file.Write(data); err != nil {
		return fileMutation{err: err}
	}
	if err := file.Sync(); err != nil {
		return fileMutation{err: err}
	}
	var staged unix.Stat_t
	if err := unix.Fstat(int(file.Fd()), &staged); err != nil {
		return fileMutation{err: err}
	}
	if err := file.Close(); err != nil {
		return fileMutation{err: err}
	}

	if err := p.current(); err != nil {
		return fileMutation{err: err}
	}
	leaf := filepath.Base(p.path)
	now, err := session.ObserveFile(filepath.Join(parent, leaf))
	if err != nil {
		return fileMutation{err: err}
	}
	if now.State != before.State {
		return fileMutation{err: errors.New("file changed before replacement")}
	}
	var flags uint
	if !before.State.Exists {
		flags = unix.RENAME_NOREPLACE
	}
	if err := unix.Renameat2(int(p.directory.Fd()), temporary, int(p.directory.Fd()), leaf, flags); err != nil {
		return fileMutation{err: err}
	}
	temporary = ""

	syncErr := p.directory.Sync()
	after, err := session.ObserveFile(filepath.Join(parent, leaf))
	if err == nil && (after.State.Device != uint64(staged.Dev) || after.State.Inode != staged.Ino || after.State.Mode != uint32(mode) || !bytes.Equal(after.Data, data)) {
		err = errors.New("file changed after replacement")
	}
	if err != nil {
		after = session.FileImage{}
	}
	return fileMutation{written: true, after: after.State, err: errors.Join(syncErr, err, p.current())}
}

// remove unlinks only the observed leaf in its pinned parent and verifies the resulting absence.
func (p fileTarget) remove(before session.FileImage) fileMutation {
	if !before.State.Exists {
		return fileMutation{err: errors.New("file removal has no existing baseline")}
	}
	if err := p.current(); err != nil {
		return fileMutation{err: err}
	}

	parent := fmt.Sprintf("/proc/self/fd/%d", p.directory.Fd())
	leaf := filepath.Base(p.path)
	now, err := session.ObserveFile(filepath.Join(parent, leaf))
	if err != nil {
		return fileMutation{err: err}
	}
	if now.State != before.State {
		return fileMutation{err: errors.New("file changed before removal")}
	}
	if err := unix.Unlinkat(int(p.directory.Fd()), leaf, 0); err != nil {
		return fileMutation{err: err}
	}

	syncErr := p.directory.Sync()
	after, err := session.ObserveFile(filepath.Join(parent, leaf))
	if err == nil && after.State.Exists {
		err = errors.New("file reappeared after removal")
	}
	return fileMutation{written: true, after: after.State, err: errors.Join(syncErr, err, p.current())}
}
