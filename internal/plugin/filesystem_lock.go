package plugin

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"time"

	lua "github.com/yuin/gopher-lua"
	"golang.org/x/sys/unix"
)

// lockWait is how long a callback waits for a file another program holds, well within the time it has itself.
const lockWait = 100 * time.Millisecond

// lockFile calls a function while no other program that locks the same file is at work, and returns what it returns.
// the lock ends with the function, whether it returns, fails or runs out of time.
func lockFile(L *lua.LState) int {
	path := L.CheckString(1)
	work := L.CheckFunction(2)
	path, err := filepath.Abs(path)
	if err != nil {
		L.RaiseError("fs.lock: %v", err)
	}

	file, err := os.OpenFile(path, os.O_CREATE|os.O_RDWR|unix.O_NONBLOCK, 0600)
	if err != nil {
		L.RaiseError("fs.lock: %v", err)
	}
	defer file.Close()
	if err := waitForLock(L.Context(), file); err != nil {
		L.RaiseError("fs.lock %q: %v", path, err)
	}

	top := L.GetTop()
	L.Push(work)
	L.Call(0, lua.MultRet)
	return L.GetTop() - top
}

// waitForLock takes the lock of an open file, which closing it gives back.
func waitForLock(ctx context.Context, file *os.File) error {
	for until := time.Now().Add(lockWait); ; time.Sleep(2 * time.Millisecond) {
		err := unix.Flock(int(file.Fd()), unix.LOCK_EX|unix.LOCK_NB)
		switch {
		case err == nil:
			return nil
		case !errors.Is(err, unix.EWOULDBLOCK) && !errors.Is(err, unix.EINTR):
			return err
		case ctx != nil && ctx.Err() != nil:
			return ctx.Err()
		case time.Now().After(until):
			return errors.New("another program holds the lock")
		}
	}
}
