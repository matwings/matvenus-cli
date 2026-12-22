package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"golang.org/x/sys/windows/registry"
)

func TestNativeWindowsInstallerUserPath(t *testing.T) {
	if os.Getenv("MATVENUS_TEST_WINDOWS_INSTALLER") != "1" {
		t.Skip("Opt in only on a disposable native Windows user/runner")
	}
	environment, err := registry.OpenKey(registry.CURRENT_USER, "Environment", registry.QUERY_VALUE|registry.SET_VALUE)
	if err != nil {
		t.Fatal(err)
	}
	defer environment.Close()
	old, kind, err := environment.GetStringValue("Path")
	absent := err == registry.ErrNotExist
	if err != nil && !absent {
		t.Fatal(err)
	}
	defer func() {
		var err error
		switch {
		case absent:
			err = environment.DeleteValue("Path")
		case kind == registry.EXPAND_SZ:
			err = environment.SetExpandStringValue("Path", old)
		default:
			err = environment.SetStringValue("Path", old)
		}
		if err != nil {
			t.Errorf("Restore owned runner PATH: %v", err)
		}
	}()
	key, _ := testKey(t)
	dir, script := installerFixture(t, key, firstVersion, nativeBinary(t, firstVersion))
	home := t.TempDir()
	install := filepath.Join(home, "用户's bin")
	for i := 0; i < 2; i++ {
		out, err := runInstaller(t, script, dir, install, home, firstVersion, false, true)
		if err != nil || out != filepath.Join(install, "matvenus.exe") {
			t.Fatalf("Native PATH install: %v: %s", err, out)
		}
	}
	actual, _, err := environment.GetStringValue("Path")
	if err != nil {
		t.Fatal(err)
	}
	count := 0
	for _, entry := range strings.Split(actual, ";") {
		if strings.EqualFold(strings.TrimRight(entry, "\\"), strings.TrimRight(install, "\\")) {
			count++
		}
	}
	if count != 1 || !strings.HasSuffix(actual, old) {
		t.Fatal("Installer did not preserve/idempotently extend the user PATH")
	}
}
