//go:build !linux && !darwin && !windows

package credentials

import "errors"

func loosenTestFile(string) error  { return errors.New("Unsupported") }
func restoreTestFile(string) error { return errors.New("Unsupported") }
