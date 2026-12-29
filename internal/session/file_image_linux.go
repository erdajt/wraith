package session

import (
	"crypto/sha256"
	"errors"
	"fmt"
	"io"
	"os"

	"golang.org/x/sys/unix"
)

// ObserveFile observes bounded regular-file bytes and identity through one descriptor.
func ObserveFile(path string) (FileImage, error) {
	var first unix.Stat_t
	if err := unix.Lstat(path, &first); err != nil {
		if errors.Is(err, unix.ENOENT) {
			return FileImage{}, nil
		}
		return FileImage{}, err
	}
	if first.Mode&unix.S_IFMT != unix.S_IFREG {
		return FileImage{}, fmt.Errorf("%s is not a regular file", path)
	}
	if first.Mode&0o7000 != 0 {
		return FileImage{}, fmt.Errorf("%s has unsupported special permission bits", path)
	}

	fd, err := unix.Open(path, unix.O_RDONLY|unix.O_NONBLOCK|unix.O_NOFOLLOW|unix.O_CLOEXEC, 0)
	if err != nil {
		return FileImage{}, err
	}
	f := os.NewFile(uintptr(fd), path)
	defer f.Close()

	var before unix.Stat_t
	if err := unix.Fstat(fd, &before); err != nil {
		return FileImage{}, err
	}
	if !sameObservation(first, before) {
		return FileImage{}, errors.New("file changed while being read")
	}
	if before.Size > MaxHistoryFileBytes {
		return FileImage{}, errors.New("file exceeds size limit")
	}

	data, err := io.ReadAll(io.LimitReader(f, MaxHistoryFileBytes+1))
	if err != nil {
		return FileImage{}, err
	}
	if len(data) > MaxHistoryFileBytes {
		return FileImage{}, errors.New("file exceeds size limit")
	}

	var after, named unix.Stat_t
	if err := unix.Fstat(fd, &after); err != nil {
		return FileImage{}, err
	}
	if err := unix.Lstat(path, &named); err != nil {
		return FileImage{}, err
	}
	if !sameObservation(before, after) || !sameObservation(after, named) || int64(len(data)) != after.Size {
		return FileImage{}, errors.New("file changed while being read")
	}

	return FileImage{Data: data, State: FileState{
		Exists: true, Mode: after.Mode & 0o777, Size: after.Size,
		Hash: fmt.Sprintf("%x", sha256.Sum256(data)), Device: uint64(after.Dev), Inode: after.Ino,
		Modified: after.Mtim.Nano(), Changed: after.Ctim.Nano(),
	}}, nil
}

func sameObservation(a, b unix.Stat_t) bool {
	return a.Dev == b.Dev && a.Ino == b.Ino && a.Mode == b.Mode && a.Size == b.Size && a.Mtim == b.Mtim && a.Ctim == b.Ctim
}
