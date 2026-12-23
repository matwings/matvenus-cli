//go:build linux || darwin

package submissions

import "os"

func snapshotFile() (*os.File, error) {
	f, err := os.CreateTemp("", "matvenus-submit-*")
	if err != nil {
		return nil, err
	}
	// Only a live descriptor remains; process death cannot leave named data.
	if err = os.Remove(f.Name()); err != nil {
		f.Close()
		os.Remove(f.Name())
		return nil, err
	}
	return f, nil
}
