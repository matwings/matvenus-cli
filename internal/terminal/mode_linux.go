//go:build linux && (amd64 || arm64)

package terminal

import "syscall"

const getMode = syscall.TCGETS
