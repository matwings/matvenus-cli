//go:build windows

package privatefs

import (
	"crypto/rand"
	"encoding/hex"
	"os"
	"path/filepath"
	"runtime"
	"unsafe"

	"golang.org/x/sys/windows"
)

var reopenSnapshot = windows.NewLazySystemDLL("kernel32.dll").NewProc("ReOpenFile")

// SnapshotFile returns a private descriptor without a directory entry. Delete on
// close also protects a crash during setup. Unsupported deletion semantics fail
// before the caller copies scientific bytes or sends a request.
func SnapshotFile() (*os.File, error) {
	id := make([]byte, 16)
	if _, err := rand.Read(id); err != nil {
		return nil, err
	}
	path := filepath.Join(os.TempDir(), "matvenus-submit-"+hex.EncodeToString(id))
	p, err := windows.UTF16PtrFromString(path)
	if err != nil {
		return nil, err
	}
	sd, err := descriptor()
	if err != nil {
		return nil, err
	}
	sa := windows.SecurityAttributes{Length: uint32(unsafe.Sizeof(windows.SecurityAttributes{})), SecurityDescriptor: sd}
	h, err := windows.CreateFile(p, windows.GENERIC_READ|windows.GENERIC_WRITE|windows.DELETE|windows.READ_CONTROL, windows.FILE_SHARE_READ|windows.FILE_SHARE_WRITE|windows.FILE_SHARE_DELETE, &sa, windows.CREATE_NEW, windows.FILE_ATTRIBUTE_TEMPORARY|windows.FILE_FLAG_DELETE_ON_CLOSE|windows.FILE_FLAG_OPEN_REPARSE_POINT, 0)
	runtime.KeepAlive(sd)
	if err != nil {
		return nil, err
	}
	f := os.NewFile(uintptr(h), path)
	if !ProtectedFile(f, false) {
		f.Close()
		return nil, os.ErrPermission
	}
	// POSIX deletion removes the name when the deleting handle closes.
	// Reopen the same file so the data handle can remain live.
	handle, _, reopenErr := reopenSnapshot.Call(
		uintptr(h), windows.DELETE,
		windows.FILE_SHARE_READ|windows.FILE_SHARE_WRITE|windows.FILE_SHARE_DELETE, 0,
	)
	deleteHandle := windows.Handle(handle)
	if deleteHandle == windows.InvalidHandle {
		f.Close()
		return nil, reopenErr
	}
	flags := uint32(windows.FILE_DISPOSITION_DELETE | windows.FILE_DISPOSITION_POSIX_SEMANTICS | windows.FILE_DISPOSITION_IGNORE_READONLY_ATTRIBUTE)
	unlinkErr := windows.SetFileInformationByHandle(deleteHandle, windows.FileDispositionInfoEx, (*byte)(unsafe.Pointer(&flags)), uint32(unsafe.Sizeof(flags)))
	closeErr := windows.CloseHandle(deleteHandle)
	if unlinkErr != nil {
		f.Close()
		return nil, unlinkErr
	}
	if closeErr != nil {
		f.Close()
		return nil, closeErr
	}
	if _, err := os.Lstat(path); !os.IsNotExist(err) {
		f.Close()
		return nil, os.ErrPermission
	}
	return f, nil
}
