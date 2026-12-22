//go:build linux || darwin

package credentials

import "os"

func loosenTestFile(path string) error  { return os.Chmod(path, 0644) }
func restoreTestFile(path string) error { return os.Chmod(path, 0600) }
