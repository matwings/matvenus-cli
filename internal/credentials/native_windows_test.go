//go:build windows

package credentials

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/hex"
	"os"
	"testing"
	"unsafe"
)

func TestWindowsCredentialABI(t *testing.T) {
	var value windowsCredential
	// Windows amd64 and arm64 share the documented CREDENTIALW pointer layout.
	if unsafe.Sizeof(value) != 80 || unsafe.Offsetof(value.Blob) != 40 || unsafe.Offsetof(value.Attributes) != 56 || unsafe.Offsetof(value.UserName) != 72 {
		t.Fatal("Credential ABI mismatch")
	}
}
func TestNativeWindowsCredentialRoundTrip(t *testing.T) {
	if os.Getenv("MATVENUS_TEST_WINDOWS_CREDENTIALS") != "1" {
		t.Skip("Explicit native current-user credential probe required")
	}
	ctx := context.Background()
	id := make([]byte, 16)
	if _, err := rand.Read(id); err != nil {
		t.Fatal(err)
	}
	origin := "https://cli-test-" + hex.EncodeToString(id) + ".invalid"
	slot := hex.EncodeToString(id)
	v := nativeVault()
	defer func() {
		if err := v.Delete(ctx, origin, slot); err != nil {
			t.Error("Owned test credential cleanup", err)
		}
	}()
	for _, size := range []int{1, 2560, 2561, 4096, 16384} {
		data := bytes.Repeat([]byte{0x82}, size)
		if err := v.Set(ctx, origin, slot, data); err != nil {
			t.Fatal("Native write", err)
		}
		if actual, err := v.Get(ctx, origin, slot); err != nil || !bytes.Equal(actual, data) {
			t.Fatal("Native read mismatch", err)
		}
		if err := v.Delete(ctx, origin, slot); err != nil {
			t.Fatal("Native delete", err)
		}
		if actual, err := v.Get(ctx, origin, slot); err != nil || len(actual) != 0 {
			t.Fatal("Native items remain", err)
		}
	}
}
