//go:build linux

package credentials

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/hex"
	"net"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/godbus/dbus/v5"
)

func TestSecretServiceUnixAddressOnly(t *testing.T) {
	for _, address := range []string{"tcp:host=127.0.0.1,port=42", "autolaunch:", "unix:path=/a;tcp:host=example.com", "unix:path=relative", "unix:path=/a,abstract=b", "unix:path=/a,path=/b", "unix:path=%00", "unix:dir=/tmp"} {
		if _, err := unixBusAddresses(address); err == nil {
			t.Fatal("Accepted unsafe bus transport")
		}
	}
	for _, address := range []string{"", "unix:path=/run/user/1000/bus", "unix:abstract=session_bus", "unix:path=/a%20b,guid=1234"} {
		if sockets, err := unixBusAddresses(address); err != nil || len(sockets) != 1 {
			t.Fatal("Rejected Unix bus", err)
		}
	}
}

func TestNativeSecretServiceUnavailableHasNoImplicitFileFallback(t *testing.T) {
	for _, address := range []string{"tcp:host=127.0.0.1,port=42", "unix:path=" + filepath.Join(t.TempDir(), "absent.sock")} {
		t.Setenv("DBUS_SESSION_BUS_ADDRESS", address)
		m := New()
		dir := filepath.Join(t.TempDir(), "private")
		ctx, cancel := context.WithTimeout(context.Background(), time.Second)
		if e := m.Save(ctx, dir, "https://unavailable.example", "secret", "system"); e == nil {
			t.Fatal("Native unavailable storage succeeded")
		}
		if key, _, e := m.Load(ctx, dir, "https://unavailable.example"); e != nil || key != "" {
			t.Fatal("Unverified Key became active", e)
		}
		if e := m.Save(ctx, dir, "https://unavailable.example", "explicit-file", "file"); e != nil {
			t.Fatal(e)
		}
		if e := m.Delete(ctx, dir, "https://unavailable.example"); e != nil {
			t.Fatal("Explicit file logout needs unavailable native service", e)
		}
		cancel()
	}
}

func TestNativeSecretServiceHandshakeRespectsContext(t *testing.T) {
	path := filepath.Join(t.TempDir(), "stalled.sock")
	listener, err := net.Listen("unix", path)
	if err != nil {
		t.Fatal(err)
	}
	accepted := make(chan net.Conn, 1)
	release := make(chan struct{})
	finished := make(chan struct{})
	go func() {
		defer close(finished)
		conn, err := listener.Accept()
		if err == nil {
			accepted <- conn
			<-release
			conn.Close()
		}
	}()
	defer func() { close(release); listener.Close(); <-finished }()
	t.Setenv("DBUS_SESSION_BUS_ADDRESS", "unix:path="+dbus.EscapeBusAddressValue(path))
	ctx, cancel := context.WithTimeout(context.Background(), 150*time.Millisecond)
	defer cancel()
	started := time.Now()
	if _, err := nativeVault().Get(ctx, "https://stalled.example", ""); err == nil {
		t.Fatal("Stalled authentication succeeded")
	}
	if time.Since(started) > 2*time.Second {
		t.Fatal("Native handshake ignored parent deadline")
	}
	select {
	case <-accepted:
	case <-time.After(time.Second):
		t.Fatal("Handshake never reached owned Unix socket")
	}
}

func TestNativeSecretServiceRoundTrip(t *testing.T) {
	if os.Getenv("MATVENUS_TEST_SECRET_SERVICE") != "1" {
		t.Skip("Explicit isolated native Secret Service probe required")
	}
	if os.Getenv("MATVENUS_TEST_DISPOSABLE_KEYRING") != "1" || os.Geteuid() != 1000 || os.Getenv("HOME") != "/home/cli-test" {
		t.Fatal("Refuse to lock a shared user's keyring; run the disposable test container")
	}
	ctx := context.Background()
	id := make([]byte, 16)
	if _, err := rand.Read(id); err != nil {
		t.Fatal(err)
	}
	origin := "https://cli-test-" + hex.EncodeToString(id) + ".invalid"
	v := nativeVault()
	defer func() {
		if err := v.Delete(ctx, origin, ""); err != nil {
			t.Error("Owned test item cleanup", err)
		}
	}()
	for _, expected := range [][]byte{[]byte("test-one"), []byte("test-two")} {
		if err := v.Set(ctx, origin, "", expected); err != nil {
			t.Fatal("Native write", err)
		}
		if actual, err := v.Get(ctx, origin, ""); err != nil || !bytes.Equal(actual, expected) {
			t.Fatal("Native read mismatch", err)
		}
	}
	if data, err := v.Get(ctx, origin+"-other", ""); err != nil || len(data) != 0 {
		t.Fatal("Cross-origin secret", err)
	}
	if err := v.Delete(ctx, origin, ""); err != nil {
		t.Fatal(err)
	}
	if actual, err := v.Get(ctx, origin, ""); err != nil || len(actual) != 0 {
		t.Fatal("Native item survived delete", err)
	}
	if err := v.Delete(ctx, origin, ""); err != nil {
		t.Fatal("Delete not idempotent", err)
	}
}

func TestNativeSecretServiceLockedCollection(t *testing.T) {
	if os.Getenv("MATVENUS_TEST_SECRET_SERVICE") != "1" {
		t.Skip("Explicit isolated native Secret Service probe required")
	}
	if os.Getenv("MATVENUS_TEST_DISPOSABLE_KEYRING") != "1" || os.Geteuid() != 1000 || os.Getenv("HOME") != "/home/cli-test" {
		t.Fatal("Refuse to lock a shared user's keyring")
	}
	ctx := context.Background()
	origin := "https://locked-keyring-test.invalid"
	// This case only runs in the disposable keyring created by the runner. Lock
	// its collection and verify failure without invoking Unlock or Prompt.
	s, err := connectService(ctx)
	if err != nil {
		t.Fatal(err)
	}
	var collection dbus.ObjectPath
	if err := s.call(secretPath, secretService+".ReadAlias", "default").Store(&collection); err != nil || !validObject(collection) {
		s.close()
		t.Fatal("No owned collection", err)
	}
	var locked []dbus.ObjectPath
	var prompt dbus.ObjectPath
	err = s.call(secretPath, secretService+".Lock", []dbus.ObjectPath{collection}).Store(&locked, &prompt)
	s.close()
	if err != nil || prompt != "/" || len(locked) != 1 {
		t.Fatal("Could not lock disposable collection", err)
	}
	dir := filepath.Join(t.TempDir(), "private")
	m := New()
	if e := m.Save(ctx, dir, origin, "locked-key", "system"); e == nil {
		t.Fatal("Locked collection accepted write")
	}
	if e := m.Save(ctx, dir, origin, "file-key", "file"); e != nil {
		t.Fatal(e)
	}
	if e := m.Delete(ctx, dir, origin); e != nil {
		t.Fatal("Locked preflight poisoned file logout", e)
	}
}
