//go:build windows

package credentials

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"time"

	"github.com/matwings/matvenus-cli/internal/api"
	"github.com/matwings/matvenus-cli/internal/privatefs"
	"golang.org/x/sys/windows"
)

func lock(ctx context.Context, root *os.Root, origin string) (func(), *api.Error) {
	name := filename(origin) + ".lock"
	f, err := privatefs.CreateExclusive(root, name)
	if os.IsExist(err) {
		info, statErr := root.Lstat(name)
		if statErr != nil || !privatefs.Protected(info, filepath.Join(root.Name(), name), false) {
			return nil, failure()
		}
		f, err = root.OpenFile(name, os.O_RDWR, 0)
	}
	if err != nil {
		return nil, failure()
	}
	if !privatefs.ProtectedFile(f, false) {
		f.Close()
		return nil, failure()
	}
	handle := windows.Handle(f.Fd())
	deadline := time.NewTimer(5 * time.Second)
	defer deadline.Stop()
	tick := time.NewTicker(10 * time.Millisecond)
	defer tick.Stop()
	overlap := windows.Overlapped{}
	for {
		if ctx.Err() != nil {
			f.Close()
			return nil, api.Local("CLI_INTERRUPTED", "Credential operation interrupted", 130)
		}
		err = windows.LockFileEx(handle, windows.LOCKFILE_EXCLUSIVE_LOCK|windows.LOCKFILE_FAIL_IMMEDIATELY, 0, 1, 0, &overlap)
		if err == nil {
			return func() {
				// Release the byte-range lock before closing the handle so waiters can proceed promptly.
				windows.UnlockFileEx(handle, 0, 1, 0, &overlap)
				f.Close()
			}, nil
		}
		if !errors.Is(err, windows.ERROR_LOCK_VIOLATION) {
			f.Close()
			return nil, failure()
		}
		select {
		case <-ctx.Done():
		case <-tick.C:
		case <-deadline.C:
			f.Close()
			return nil, failure()
		}
	}
}
