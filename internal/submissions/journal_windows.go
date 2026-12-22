//go:build windows

package submissions

import (
	"errors"
	"os"
	"path/filepath"
	"strings"

	"github.com/matwings/matvenus-cli/internal/privatefs"
	"golang.org/x/sys/windows"
)

func open(dir string) (*os.Root, error) {
	path := filepath.Join(dir, "submissions")
	if err := privatefs.MkdirAll(path); err != nil {
		return nil, err
	}
	info, err := os.Lstat(path)
	if err != nil || !privatefs.Protected(info, path, true) {
		return nil, errors.New("Private submission directory unavailable")
	}
	if err := localNTFS(path); err != nil {
		return nil, err
	}
	return os.OpenRoot(path)
}
func localNTFS(path string) error {
	p, err := windows.UTF16PtrFromString(path)
	if err != nil {
		return err
	}
	var volume [32768]uint16
	if err := windows.GetVolumePathName(p, &volume[0], uint32(len(volume))); err != nil {
		return err
	}
	if windows.GetDriveType(&volume[0]) != windows.DRIVE_FIXED {
		return errors.New("Submission state requires local fixed storage")
	}
	var fs [64]uint16
	if err := windows.GetVolumeInformation(&volume[0], nil, 0, nil, nil, nil, &fs[0], uint32(len(fs))); err != nil {
		return err
	}
	if !strings.EqualFold(windows.UTF16ToString(fs[:]), "NTFS") {
		return errors.New("Submission state requires NTFS")
	}
	return nil
}
func commitRecord(root *os.Root, temp, name string) error {
	from, err := windows.UTF16PtrFromString(filepath.Join(root.Name(), temp))
	if err != nil {
		return err
	}
	to, err := windows.UTF16PtrFromString(filepath.Join(root.Name(), name))
	if err != nil {
		return err
	}
	// Same-directory publication, with no copy or replace flag: first complete
	// identity wins. A conflicting record must never be overwritten by a retry.
	err = windows.MoveFileEx(from, to, windows.MOVEFILE_WRITE_THROUGH)
	if err != nil && !os.IsExist(err) {
		return err
	}
	// Also flush the winning file on a concurrent publication. A loser must not
	// rely on the original writer surviving to finish a later data flush.
	f, err := root.OpenFile(name, os.O_RDWR, 0)
	if err != nil {
		return err
	}
	defer f.Close()
	if !privatefs.ProtectedFile(f, false) {
		return errors.New("Unprotected published submission record")
	}
	return f.Sync()
}
func safeRecord(root *os.Root, name string, info os.FileInfo) bool {
	return privatefs.Protected(info, filepath.Join(root.Name(), name), false)
}
func safeRecordHandle(f *os.File) bool { return privatefs.ProtectedFile(f, false) }
func snapshotFile() (*os.File, error)  { return privatefs.SnapshotFile() }
