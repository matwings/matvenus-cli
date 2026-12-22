//go:build (!linux && !darwin && !windows) || (linux && !amd64 && !arm64)

package terminal

import "os"

func IsTerminal(*os.File) bool { return false }
