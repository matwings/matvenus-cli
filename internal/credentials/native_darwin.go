//go:build darwin

package credentials

import (
	"context"
	"errors"
	"fmt"
	"runtime"
	"strings"
	"sync"
	"unsafe"

	"github.com/ebitengine/purego"
)

// Use the native Security framework in-process. In particular, never invoke
// /usr/bin/security with a Key in its arguments. The login keychain is local;
// synchronizable items are excluded. Framework handles live for this process.
type keychain struct {
	stringCreate                 func(uintptr, string, uint32) uintptr
	dictCreate                   func(uintptr, int, unsafe.Pointer, unsafe.Pointer) uintptr
	dictSet                      func(uintptr, uintptr, uintptr)
	dataCreate                   func(uintptr, []byte, int) uintptr
	dataLength                   func(uintptr) int
	dataBytes                    func(uintptr) *byte
	typeID                       func(uintptr) uintptr
	dataTypeID                   func() uintptr
	release                      func(uintptr)
	copy                         func(uintptr, *uintptr) int32
	add                          func(uintptr, *uintptr) int32
	update                       func(uintptr, uintptr) int32
	delete                       func(uintptr) int32
	getUI                        func(*uint8) int32
	setUI                        func(uint8) int32
	constants                    map[string]uintptr
	keyCallbacks, valueCallbacks unsafe.Pointer
}

const (
	itemNotFound  = int32(-25300)
	duplicateItem = int32(-25299)
)

var nativeMu sync.Mutex
var loadKeychain = sync.OnceValues(initKeychain)

func initKeychain() (*keychain, error) {
	cf, err := purego.Dlopen("/System/Library/Frameworks/CoreFoundation.framework/CoreFoundation", purego.RTLD_NOW|purego.RTLD_LOCAL)
	if err != nil {
		return nil, errors.New("CoreFoundation unavailable")
	}
	sec, err := purego.Dlopen("/System/Library/Frameworks/Security.framework/Security", purego.RTLD_NOW|purego.RTLD_LOCAL)
	if err != nil {
		purego.Dlclose(cf)
		return nil, errors.New("Security framework unavailable")
	}
	ok := false
	defer func() {
		if !ok {
			purego.Dlclose(sec)
			purego.Dlclose(cf)
		}
	}()
	k := &keychain{constants: make(map[string]uintptr)}
	// Let the native dlsym return pointers directly, rather than converting an
	// integer address into a Go pointer. Exported CF constants contain CF refs;
	// dictionary callback constants are structs and use their symbol addresses.
	var symbol func(uintptr, string) unsafe.Pointer
	purego.RegisterLibFunc(&symbol, purego.RTLD_DEFAULT, "dlsym")
	for _, name := range []string{"kCFBooleanTrue", "kCFBooleanFalse"} {
		p := symbol(cf, name)
		if p == nil {
			return nil, errors.New("CoreFoundation constant unavailable")
		}
		k.constants[name] = *(*uintptr)(p)
	}
	for _, name := range []string{"kSecClass", "kSecClassGenericPassword", "kSecAttrService", "kSecAttrAccount", "kSecAttrSynchronizable", "kSecValueData", "kSecReturnData", "kSecMatchLimit", "kSecMatchLimitOne", "kSecUseAuthenticationUI", "kSecUseAuthenticationUIFail"} {
		p := symbol(sec, name)
		if p == nil {
			return nil, errors.New("Security constant unavailable")
		}
		k.constants[name] = *(*uintptr)(p)
	}
	k.keyCallbacks = symbol(cf, "kCFTypeDictionaryKeyCallBacks")
	k.valueCallbacks = symbol(cf, "kCFTypeDictionaryValueCallBacks")
	if k.keyCallbacks == nil || k.valueCallbacks == nil {
		return nil, errors.New("CoreFoundation callbacks unavailable")
	}
	for _, binding := range []struct {
		handle uintptr
		name   string
		target any
	}{
		{cf, "CFStringCreateWithCString", &k.stringCreate},
		{cf, "CFDictionaryCreateMutable", &k.dictCreate},
		{cf, "CFDictionarySetValue", &k.dictSet},
		{cf, "CFDataCreate", &k.dataCreate},
		{cf, "CFDataGetLength", &k.dataLength},
		{cf, "CFDataGetBytePtr", &k.dataBytes},
		{cf, "CFGetTypeID", &k.typeID},
		{cf, "CFDataGetTypeID", &k.dataTypeID},
		{cf, "CFRelease", &k.release},
		{sec, "SecItemCopyMatching", &k.copy},
		{sec, "SecItemAdd", &k.add},
		{sec, "SecItemUpdate", &k.update},
		{sec, "SecItemDelete", &k.delete},
		{sec, "SecKeychainGetUserInteractionAllowed", &k.getUI},
		{sec, "SecKeychainSetUserInteractionAllowed", &k.setUI},
	} {
		p, err := purego.Dlsym(binding.handle, binding.name)
		if err != nil {
			return nil, errors.New("Keychain function unavailable")
		}
		purego.RegisterFunc(binding.target, p)
	}
	ok = true
	return k, nil
}

func statusError(status int32) error {
	if status == 0 {
		return nil
	}
	return fmt.Errorf("Keychain OSStatus %d", status)
}

func withKeychain(operation func(*keychain) error) error {
	nativeMu.Lock()
	defer nativeMu.Unlock()
	k, err := loadKeychain()
	if err != nil {
		return err
	}
	// SecItem's UI flag alone does not suppress legacy login-keychain prompts.
	// Disable interaction for this process during the operation, then restore it.
	var previous uint8
	if err = statusError(k.getUI(&previous)); err != nil {
		return err
	}
	if err = statusError(k.setUI(0)); err != nil {
		return err
	}
	// Restoring the process UI preference is best-effort cleanup, not a failed
	// credential write after SecItemUpdate has already committed successfully.
	defer k.setUI(previous)
	return operation(k)
}

func (k *keychain) dictionary() uintptr {
	return k.dictCreate(0, 0, k.keyCallbacks, k.valueCallbacks)
}
func (k *keychain) set(dict uintptr, name string, value uintptr) {
	k.dictSet(dict, k.constants[name], value)
}
func (k *keychain) query(origin, slot string) (uintptr, error) {
	if origin == "" || strings.ContainsRune(origin, '\x00') {
		return 0, errors.New("Invalid Keychain origin")
	}
	dict := k.dictionary()
	service := k.stringCreate(0, "MatwingsVenus Open Platform CLI", 0x08000100) // UTF-8
	account := k.stringCreate(0, nativeFilename(origin, slot), 0x08000100)
	if dict == 0 || service == 0 || account == 0 {
		for _, ref := range []uintptr{dict, service, account} {
			if ref != 0 {
				k.release(ref)
			}
		}
		return 0, errors.New("Keychain allocation failed")
	}
	defer k.release(service)
	defer k.release(account)
	k.set(dict, "kSecClass", k.constants["kSecClassGenericPassword"])
	k.set(dict, "kSecAttrService", service)
	k.set(dict, "kSecAttrAccount", account)
	k.set(dict, "kSecAttrSynchronizable", k.constants["kCFBooleanFalse"])
	k.set(dict, "kSecUseAuthenticationUI", k.constants["kSecUseAuthenticationUIFail"])
	return dict, nil
}

type keychainVault struct{}

func nativeVault() Vault { return keychainVault{} }

func (keychainVault) Get(ctx context.Context, origin, slot string) ([]byte, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	var data []byte
	err := withKeychain(func(k *keychain) error {
		query, err := k.query(origin, slot)
		if err != nil {
			return err
		}
		defer k.release(query)
		k.set(query, "kSecReturnData", k.constants["kCFBooleanTrue"])
		k.set(query, "kSecMatchLimit", k.constants["kSecMatchLimitOne"])
		var result uintptr
		status := k.copy(query, &result)
		if result != 0 {
			defer k.release(result)
		}
		if status == itemNotFound {
			return nil
		}
		if err = statusError(status); err != nil {
			return err
		}
		if result == 0 || k.typeID(result) != k.dataTypeID() {
			return errors.New("Invalid Keychain data type")
		}
		length := k.dataLength(result)
		if length <= 0 || length > 16384 {
			return errors.New("Invalid Keychain data size")
		}
		ptr := k.dataBytes(result)
		if ptr == nil {
			return errors.New("Invalid Keychain data")
		}
		data = append([]byte(nil), unsafe.Slice(ptr, length)...)
		return nil
	})
	return data, err
}

func (keychainVault) Set(ctx context.Context, origin, slot string, data []byte) error {
	if err := ctx.Err(); err != nil {
		return errNativeWriteNotStarted
	}
	if len(data) == 0 || len(data) > 16384 {
		return errors.New("Invalid Keychain data size")
	}
	return withKeychain(func(k *keychain) error {
		query, err := k.query(origin, slot)
		if err != nil {
			return err
		}
		defer k.release(query)
		attributes := k.dictionary()
		value := k.dataCreate(0, data, len(data)) // Copies data; never retains Go memory.
		runtime.KeepAlive(data)
		if attributes == 0 || value == 0 {
			if attributes != 0 {
				k.release(attributes)
			}
			if value != 0 {
				k.release(value)
			}
			return errors.New("Keychain allocation failed")
		}
		defer k.release(attributes)
		defer k.release(value)
		k.set(attributes, "kSecValueData", value)
		status := k.update(query, attributes)
		if status == itemNotFound {
			k.set(query, "kSecValueData", value)
			status = k.add(query, nil)
			if status == duplicateItem {
				// Another process added the item first. Update it without a delete.
				// The add-only value must not constrain the update query.
				fresh, err := k.query(origin, slot)
				if err != nil {
					return err
				}
				defer k.release(fresh)
				status = k.update(fresh, attributes)
			}
		}
		return statusError(status)
	})
}

func (keychainVault) Delete(ctx context.Context, origin, slot string) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	return withKeychain(func(k *keychain) error {
		query, err := k.query(origin, slot)
		if err != nil {
			return err
		}
		defer k.release(query)
		status := k.delete(query)
		if status == itemNotFound {
			return nil
		}
		return statusError(status)
	})
}
