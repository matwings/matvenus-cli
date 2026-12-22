//go:build linux || darwin

package submissions

import (
	"errors"
	"os"
	"path/filepath"
)

func open(dir string) (*os.Root, error) {
	path := filepath.Join(dir, "submissions")
	if err := os.MkdirAll(path, 0700); err != nil {
		return nil, err
	}
	// Another process may have created a directory but not flushed its parent.
	// Persist all ancestors before relying on this namespace for a POST.
	for current := path; filepath.Dir(current) != current; current = filepath.Dir(current) {
		parent, err := os.Open(filepath.Dir(current))
		if err != nil {
			return nil, err
		}
		err = parent.Sync()
		parent.Close()
		if err != nil {
			return nil, err
		}
	}
	info, err := os.Lstat(path)
	if err != nil {
		return nil, err
	}
	if !info.IsDir() || info.Mode()&os.ModeSymlink != 0 {
		return nil, errors.New("Invalid submissions directory")
	}
	return os.OpenRoot(path)
}
func commitRecord(root *os.Root, temp, name string) error {
	if err := root.Link(temp, name); err != nil && !os.IsExist(err) {
		return err
	}
	directory, err := root.Open(".")
	if err != nil {
		return err
	}
	defer directory.Close()
	return directory.Sync()
}
func safeRecord(_ *os.Root, _ string, info os.FileInfo) bool { return info.Mode().IsRegular() }
func safeRecordHandle(f *os.File) bool {
	info, err := f.Stat()
	return err == nil && info.Mode().IsRegular()
}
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
