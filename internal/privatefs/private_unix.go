//go:build linux || darwin

// Package privatefs creates and verifies current-user-only local CLI storage.
package privatefs

import (
	"os"
	"syscall"
)

func Supported() bool                        { return true }
func NoFollowFlag() int                      { return syscall.O_NOFOLLOW }
func MkdirAll(path string) error             { return os.MkdirAll(path, 0700) }
func Mkdir(root *os.Root, name string) error { return root.Mkdir(name, 0700) }
func CreateExclusive(root *os.Root, name string) (*os.File, error) {
	return root.OpenFile(name, os.O_CREATE|os.O_EXCL|os.O_RDWR, 0600)
}
func Protected(info os.FileInfo, _ string, dir bool) bool {
	stat, ok := info.Sys().(*syscall.Stat_t)
	if !ok || stat.Uid != uint32(os.Geteuid()) {
		return false
	}
	if dir {
		return info.IsDir() && info.Mode().Perm() == 0700
	}
	return info.Mode().IsRegular() && info.Mode().Perm() == 0600 && stat.Nlink <= 1
}
func ProtectedFile(f *os.File, dir bool) bool {
	info, err := f.Stat()
	return err == nil && Protected(info, f.Name(), dir)
}
