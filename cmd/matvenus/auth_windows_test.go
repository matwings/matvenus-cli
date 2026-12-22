//go:build windows

package main

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func nativeWindowsCLI(t *testing.T) string {
	t.Helper()
	binary := filepath.Join(t.TempDir(), "matvenus.exe")
	ctx, cancel := context.WithTimeout(context.Background(), 90*time.Second)
	defer cancel()
	build := exec.CommandContext(ctx, "go", "build", "-trimpath", "-o", binary, ".")
	build.Env = append(os.Environ(), "CGO_ENABLED=0", "GOTOOLCHAIN=local")
	if err := build.Run(); err != nil {
		t.Fatal("Native CLI build failed", err)
	}
	return binary
}

func TestNativeWindowsCredentialCLIContract(t *testing.T) {
	if os.Getenv("MATVENUS_TEST_WINDOWS_CREDENTIALS") != "1" {
		t.Skip("Explicit native Windows credential probe required")
	}
	binary := nativeWindowsCLI(t)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		key := strings.TrimPrefix(r.Header.Get("Authorization"), "Bearer ")
		w.Header().Set("Content-Type", "application/json")
		if key != "native-one" && key != "native-two" && key != "environment-key" {
			w.WriteHeader(401)
			fmt.Fprint(w, `{"code":"AUTH_INVALID","message":"Denied","request_id":"test"}`)
			return
		}
		id := "abcdef00-0000-4000-8000-000000000002"
		if key == "native-two" {
			id = "abcdef00-0000-4000-8000-000000000003"
		}
		fmt.Fprintf(w, `{"id":"abcdef00-0000-4000-8000-000000000001","api_key_id":%q,"status":"ACTIVE","auth_kind":"key"}`, id)
	}))
	defer server.Close()
	appdata := filepath.Join(t.TempDir(), "appdata")
	call := func(key, envKey string, expected int, args ...string) map[string]any {
		ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
		defer cancel()
		cmd := exec.CommandContext(ctx, binary, append([]string{"--json", "--api-url", server.URL, "--allow-local-http"}, args...)...)
		env := []string{}
		for _, entry := range os.Environ() {
			name, _, _ := strings.Cut(entry, "=")
			if !strings.EqualFold(name, "APPDATA") && !strings.HasPrefix(strings.ToUpper(name), "MATVENUS_") {
				env = append(env, entry)
			}
		}
		cmd.Env = append(env, "APPDATA="+appdata, "MATVENUS_API_KEY="+envKey)
		if key != "" {
			cmd.Stdin = strings.NewReader(key + "\n")
		}
		out, err := cmd.CombinedOutput()
		for _, secret := range []string{"native-one", "native-two", "environment-key", "invalid-key"} {
			if strings.Contains(string(out), secret) {
				t.Fatal("Credential leaked")
			}
		}
		code := 0
		if err != nil {
			if exit, ok := err.(*exec.ExitError); ok {
				code = exit.ExitCode()
			} else {
				t.Fatal("Native process failed", err)
			}
		}
		if code != expected {
			t.Fatalf("Unexpected native exit %d: %s", code, out)
		}
		var result map[string]any
		if json.Unmarshal(out, &result) != nil {
			t.Fatal("Invalid native JSON")
		}
		return result
	}
	defer call("", "", 0, "logout") // Only generated item IDs under the owned marker.
	if call("native-one", "environment-key", 0, "login", "--with-key-stdin")["credential_source"] != "system" {
		t.Fatal("Default login did not use native store")
	}
	if call("", "", 0, "auth", "status")["credential_source"] != "system" {
		t.Fatal("Separate process did not load native Key")
	}
	call("invalid-key", "", 3, "login", "--with-key-stdin")
	if call("", "", 0, "whoami")["api_key_id"] != "abcdef00-0000-4000-8000-000000000002" {
		t.Fatal("Rejected login replaced Key")
	}
	call("native-two", "", 0, "login", "--with-key-stdin")
	if call("", "", 0, "whoami")["api_key_id"] != "abcdef00-0000-4000-8000-000000000003" {
		t.Fatal("Confirmed native replacement unreadable")
	}
	call("", "environment-key", 0, "logout")
	call("", "", 3, "auth", "status")
}
