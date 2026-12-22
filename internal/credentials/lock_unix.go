//go:build linux || darwin

package credentials

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"syscall"
	"time"

	"github.com/matwings/matvenus-cli/internal/api"
	"github.com/matwings/matvenus-cli/internal/privatefs"
)

func lock(ctx context.Context, root *os.Root, origin string) (func(), *api.Error) {
	name := filename(origin) + ".lock"
	f, err := privatefs.CreateExclusive(root, name)
	if os.IsExist(err) {
		info, statErr := root.Lstat(name)
		if statErr != nil || !privatefs.Protected(info, filepath.Join(root.Name(), name), false) {
			return nil, failure()
		}
		f, err = root.OpenFile(name, os.O_RDWR|privatefs.NoFollowFlag(), 0)
	}
	if err != nil {
		return nil, failure()
	}
	if !privatefs.ProtectedFile(f, false) {
		f.Close()
		return nil, failure()
	}
	deadline := time.NewTimer(5 * time.Second)
	defer deadline.Stop()
	tick := time.NewTicker(10 * time.Millisecond)
	defer tick.Stop()
	for {
		if ctx.Err() != nil {
			f.Close()
			return nil, api.Local("CLI_INTERRUPTED", "Credential operation interrupted", 130)
		}
		err = syscall.Flock(int(f.Fd()), syscall.LOCK_EX|syscall.LOCK_NB)
		if err == nil {
			return func() { f.Close() }, nil // Closing releases this process's lock.
		}
		if !errors.Is(err, syscall.EWOULDBLOCK) && !errors.Is(err, syscall.EINTR) {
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
