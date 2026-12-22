//go:build !linux && !darwin && !windows

package submissions

import (
	"errors"
	"os"
)

func open(string) (*os.Root, error) { return nil, errors.New("Submission publication unsupported") }
func commitRecord(*os.Root, string, string) error {
	return errors.New("Submission publication unsupported")
}
func safeRecord(*os.Root, string, os.FileInfo) bool { return false }
func safeRecordHandle(*os.File) bool                { return false }
func snapshotFile() (*os.File, error)               { return nil, errors.New("Submission snapshots unsupported") }
