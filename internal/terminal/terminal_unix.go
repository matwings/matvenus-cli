//go:build darwin || (linux && (amd64 || arm64))

package terminal

import (
	"os"
	"syscall"
	"unsafe"
)

func IsTerminal(file *os.File) bool {
	var mode syscall.Termios
	_, _, errno := syscall.Syscall(syscall.SYS_IOCTL, file.Fd(), getMode, uintptr(unsafe.Pointer(&mode)))
	return errno == 0
}
