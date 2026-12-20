package ui

import (
	"crypto/sha256"
	"errors"
	"fmt"
	"io"
	"os"

	"github.com/erdajt/wraith/internal/session"
	"golang.org/x/sys/unix"
)

// fileImage observes bounded regular-file bytes and identity through one descriptor.
func fileImage(path string) (session.FileImage, error) {
	var first unix.Stat_t
	if err := unix.Lstat(path, &first); err != nil {
		if errors.Is(err, unix.ENOENT) {
			return session.FileImage{}, nil
		}
		return session.FileImage{}, err
	}
	if first.Mode&unix.S_IFMT != unix.S_IFREG {
		return session.FileImage{}, fmt.Errorf("%s is not a regular file", path)
	}
	if first.Mode&0o7000 != 0 {
		return session.FileImage{}, fmt.Errorf("%s has unsupported special permission bits", path)
	}

	fd, err := unix.Open(path, unix.O_RDONLY|unix.O_NONBLOCK|unix.O_NOFOLLOW|unix.O_CLOEXEC, 0)
	if err != nil {
		return session.FileImage{}, err
	}
	f := os.NewFile(uintptr(fd), path)
	defer f.Close()

	var before unix.Stat_t
	if err := unix.Fstat(fd, &before); err != nil {
		return session.FileImage{}, err
	}
	if !sameFileObservation(first, before) {
		return session.FileImage{}, errors.New("file changed while being read")
	}
	if before.Size > changeLimit {
		return session.FileImage{}, errors.New("file exceeds size limit")
	}

	data, err := io.ReadAll(io.LimitReader(f, changeLimit+1))
	if err != nil {
		return session.FileImage{}, err
	}
	if len(data) > changeLimit {
		return session.FileImage{}, errors.New("file exceeds size limit")
	}

	var after, named unix.Stat_t
	if err := unix.Fstat(fd, &after); err != nil {
		return session.FileImage{}, err
	}
	if err := unix.Lstat(path, &named); err != nil {
		return session.FileImage{}, err
	}
	if !sameFileObservation(before, after) || !sameFileObservation(after, named) || int64(len(data)) != after.Size {
		return session.FileImage{}, errors.New("file changed while being read")
	}

	return session.FileImage{Data: data, State: session.FileState{
		Exists: true, Mode: after.Mode & 0o777, Size: after.Size,
		Hash: fmt.Sprintf("%x", sha256.Sum256(data)), Device: uint64(after.Dev), Inode: after.Ino,
		Modified: after.Mtim.Nano(), Changed: after.Ctim.Nano(),
	}}, nil
}

func sameFileObservation(a, b unix.Stat_t) bool {
	return a.Dev == b.Dev && a.Ino == b.Ino && a.Mode == b.Mode && a.Size == b.Size && a.Mtim == b.Mtim && a.Ctim == b.Ctim
}

// fileText preserves the missing-file error for command watching and undo.
func fileText(path string) ([]byte, error) {
	image, err := fileImage(path)
	if err != nil {
		return nil, err
	}
	if !image.State.Exists {
		return nil, &os.PathError{Op: "read", Path: path, Err: os.ErrNotExist}
	}
	return image.Data, nil
}
