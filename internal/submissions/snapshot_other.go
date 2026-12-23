//go:build !linux && !darwin && !windows

package submissions

import (
	"errors"
	"os"
)

func snapshotFile() (*os.File, error) { return nil, errors.New("Submission snapshots unsupported") }
