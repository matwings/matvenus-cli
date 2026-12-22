//go:build windows

package credentials

import (
	"context"
	"errors"
	"runtime"
	"unsafe"

	"golang.org/x/sys/windows"
)

type windowsCredential struct {
	Flags          uint32
	Type           uint32
	TargetName     *uint16
	Comment        *uint16
	LastWritten    windows.Filetime
	BlobSize       uint32
	Blob           *byte
	Persist        uint32
	AttributeCount uint32
	Attributes     unsafe.Pointer
	TargetAlias    *uint16
	UserName       *uint16
}

var credentialDLL = windows.NewLazySystemDLL("advapi32.dll")
var credRead = credentialDLL.NewProc("CredReadW")
var credWrite = credentialDLL.NewProc("CredWriteW")
var credDelete = credentialDLL.NewProc("CredDeleteW")
var credFree = credentialDLL.NewProc("CredFree")

type windowsParts struct{}

func nativeVault() Vault { return chunkedVault{parts: windowsParts{}} }

func (windowsParts) Read(ctx context.Context, target string) ([]byte, error) {
	if ctx.Err() != nil {
		return nil, ctx.Err()
	}
	name, err := windows.UTF16PtrFromString(target)
	if err != nil || credRead.Find() != nil || credFree.Find() != nil {
		return nil, errors.New("Credential API unavailable")
	}
	var value *windowsCredential
	ok, _, callErr := credRead.Call(uintptr(unsafe.Pointer(name)), 1, 0, uintptr(unsafe.Pointer(&value)))
	runtime.KeepAlive(name)
	if ok == 0 {
		if errors.Is(callErr, windows.ERROR_NOT_FOUND) {
			return nil, nil
		}
		return nil, errors.New("Native credential read failed")
	}
	if value == nil {
		return nil, errors.New("Invalid native credential")
	}
	defer credFree.Call(uintptr(unsafe.Pointer(value)))
	if value.Type != 1 || value.Persist != 2 || value.BlobSize < 1 || value.BlobSize > credentialChunkSize || value.Blob == nil || value.TargetName == nil || windows.UTF16PtrToString(value.TargetName) != target {
		return nil, errors.New("Invalid native credential")
	}
	return append([]byte(nil), unsafe.Slice(value.Blob, int(value.BlobSize))...), nil
}
func (windowsParts) Write(ctx context.Context, target string, data []byte) error {
	if ctx.Err() != nil || len(data) == 0 || len(data) > credentialChunkSize || credWrite.Find() != nil {
		return errNativeWriteNotStarted
	}
	name, err := windows.UTF16PtrFromString(target)
	if err != nil {
		return errNativeWriteNotStarted
	}
	value := windowsCredential{Type: 1, TargetName: name, BlobSize: uint32(len(data)), Blob: &data[0], Persist: 2}
	ok, _, _ := credWrite.Call(uintptr(unsafe.Pointer(&value)), 0)
	runtime.KeepAlive(name)
	runtime.KeepAlive(data)
	runtime.KeepAlive(value)
	if ok == 0 {
		return errors.New("Native credential write not confirmed")
	}
	return nil
}
func (windowsParts) Delete(ctx context.Context, target string) error {
	if ctx.Err() != nil {
		return ctx.Err()
	}
	name, err := windows.UTF16PtrFromString(target)
	if err != nil || credDelete.Find() != nil {
		return errors.New("Credential API unavailable")
	}
	ok, _, callErr := credDelete.Call(uintptr(unsafe.Pointer(name)), 1, 0)
	runtime.KeepAlive(name)
	if ok != 0 || errors.Is(callErr, windows.ERROR_NOT_FOUND) {
		return nil
	}
	return errors.New("Native credential deletion not confirmed")
}
