//go:build darwin

package credentials

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/hex"
	"os"
	"testing"
)

func TestNativeKeychainRoundTrip(t *testing.T) {
	if os.Getenv("MATVENUS_TEST_NATIVE_KEYCHAIN") != "1" {
		t.Skip("Explicit native Keychain probe; only isolated test items are created")
	}
	id := make([]byte, 16)
	if _, err := rand.Read(id); err != nil {
		t.Fatal(err)
	}
	origin := "https://cli-test-" + hex.EncodeToString(id) + ".invalid"
	v := nativeVault()
	ctx := context.Background()
	defer func() {
		if err := v.Delete(ctx, origin, ""); err != nil {
			t.Error("Owned test item cleanup:", err)
		}
	}()
	if data, err := v.Get(ctx, origin, ""); err != nil || len(data) != 0 {
		t.Fatal("new test item exists", err)
	}
	for _, expected := range [][]byte{[]byte("non-secret-test-one"), []byte("non-secret-test-two")} {
		if err := v.Set(ctx, origin, "", expected); err != nil {
			t.Fatal("native write:", err)
		}
		if actual, err := v.Get(ctx, origin, ""); err != nil || !bytes.Equal(actual, expected) {
			t.Fatal("native read mismatch", err)
		}
	}
	if err := v.Delete(ctx, origin, ""); err != nil {
		t.Fatal(err)
	}
	if data, err := v.Get(ctx, origin, ""); err != nil || len(data) != 0 {
		t.Fatal("native item remains", err)
	}
}
