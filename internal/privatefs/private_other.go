//go:build !linux && !darwin && !windows

package privatefs

import (
	"errors"
	"os"
)

func Supported() bool              { return false }
func NoFollowFlag() int            { return 0 }
func MkdirAll(string) error        { return errors.New("Private filesystem unsupported") }
func Mkdir(*os.Root, string) error { return errors.New("Private filesystem unsupported") }
func CreateExclusive(*os.Root, string) (*os.File, error) {
	return nil, errors.New("Private filesystem unsupported")
}
func Protected(os.FileInfo, string, bool) bool { return false }
func ProtectedFile(*os.File, bool) bool        { return false }
