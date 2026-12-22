package credentials

import (
	"context"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"testing"

	"github.com/matwings/matvenus-cli/internal/privatefs"
)

func TestProtectedCredentialIsolation(t *testing.T) {
	if !privatefs.Supported() {
		t.Skip("Native protected file store not implemented on this OS")
	}
	dir := filepath.Join(t.TempDir(), "private")
	m := &Manager{}
	ctx := context.Background()
	a, b := "https://a.example", "https://b.example"
	if e := m.Save(ctx, dir, a, "key-a", "file"); e != nil {
		t.Fatal(e)
	}
	if key, _, e := m.Load(ctx, dir, b); e != nil || key != "" {
		t.Fatal("origin leak")
	}
	if e := m.Save(ctx, dir, b, "key-b", "file"); e != nil {
		t.Fatal(e)
	}
	var wg sync.WaitGroup
	for i := 0; i < 8; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			if e := m.Save(ctx, dir, a, "key-a", "file"); e != nil {
				t.Error(e)
			}
			if key, _, e := m.Load(ctx, dir, a); e != nil || key != "key-a" {
				t.Error("partial credential", e)
			}
		}()
	}
	wg.Wait()
	if e := m.Delete(ctx, dir, a); e != nil {
		t.Fatal(e)
	}
	if key, _, e := m.Load(ctx, dir, a); e != nil || key != "" {
		t.Fatal("logout failed")
	}
	if key, _, e := m.Load(ctx, dir, b); e != nil || key != "key-b" {
		t.Fatal("other origin changed")
	}
	files, err := os.ReadDir(filepath.Join(dir, "credentials"))
	if err != nil {
		t.Fatal(err)
	}
	for _, file := range files {
		if strings.HasPrefix(file.Name(), ".credential-") {
			t.Fatal("temporary credential remained")
		}
	}
}
func TestCredentialPermissionsAndSymlinks(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("Windows ACL/reparse cases have native Windows tests")
	}
	if !privatefs.Supported() {
		t.Skip("Native protected file store not implemented on this OS")
	}
	dir := filepath.Join(t.TempDir(), "private")
	m := &Manager{}
	ctx := context.Background()
	origin := "https://a.example"
	if e := m.Save(ctx, dir, origin, "private-key", "file"); e != nil {
		t.Fatal(e)
	}
	path := filepath.Join(dir, "credentials", filename(origin))
	if err := os.Chmod(path, 0644); err != nil {
		t.Fatal(err)
	}
	if _, _, e := m.Load(ctx, dir, origin); e == nil {
		t.Fatal("read insecure credential")
	}
	if e := m.Save(ctx, dir, origin, "new-key", "file"); e == nil {
		t.Fatal("replaced insecure credential")
	}
	if err := os.Chmod(path, 0600); err != nil {
		t.Fatal(err)
	}
	other := filepath.Join(t.TempDir(), "alias")
	if err := os.Link(path, other); err != nil {
		t.Fatal(err)
	}
	if _, _, e := m.Load(ctx, dir, origin); e == nil {
		t.Fatal("read hard-linked credential")
	}
	if err := os.Remove(other); err != nil {
		t.Fatal(err)
	}
	if err := os.Rename(path, other); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(other, path); err != nil {
		t.Fatal(err)
	}
	if _, _, e := m.Load(ctx, dir, origin); e == nil {
		t.Fatal("followed credential symlink")
	}
	if e := m.Delete(ctx, dir, origin); e == nil {
		t.Fatal("deleted credential symlink")
	}
	if err := os.Chmod(dir, 0755); err != nil {
		t.Fatal(err)
	}
	if _, _, e := m.Load(ctx, dir, origin); e == nil {
		t.Fatal("accepted insecure directory")
	}
}
