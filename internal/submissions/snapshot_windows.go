//go:build windows

package submissions

import (
	"os"

	"github.com/matwings/matvenus-cli/internal/privatefs"
)

func snapshotFile() (*os.File, error) { return privatefs.SnapshotFile() }
