package main

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/matwings/matvenus-cli/internal/credentials"
)

func TestContractProtectedLoginStatusLogout(t *testing.T) {
	if runtime.GOOS != "linux" && runtime.GOOS != "darwin" && runtime.GOOS != "windows" {
		t.Skip("Protected file backend not implemented on this OS")
	}
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("XDG_CONFIG_HOME", filepath.Join(home, "config"))
	t.Setenv("APPDATA", filepath.Join(home, "appdata"))
	t.Setenv("MATVENUS_API_URL", "")
	t.Setenv("MATVENUS_API_KEY", "environment-key")
	seen := []string{}
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		key := strings.TrimPrefix(r.Header.Get("Authorization"), "Bearer ")
		seen = append(seen, key)
		w.Header().Set("Content-Type", "application/json")
		if key == "rejected-key" {
			w.WriteHeader(401)
			fmt.Fprint(w, `{"code":"AUTH_INVALID","message":"Denied","request_id":"r1"}`)
			return
		}
		fmt.Fprint(w, `{"id":"abcdef00-0000-4000-8000-000000000001","api_key_id":"abcdef00-0000-4000-8000-000000000002","status":"ACTIVE","auth_kind":"key"}`)
	}))
	defer server.Close()
	call := func(input string, args ...string) (int, string) {
		var out, diag bytes.Buffer
		args = append([]string{"--json", "--api-url", server.URL, "--allow-local-http"}, args...)
		code := runInput(context.Background(), args, strings.NewReader(input), &out, &diag)
		for _, secret := range []string{"environment-key", "saved-key", "rejected-key"} {
			if strings.Contains(out.String()+diag.String(), secret) {
				t.Fatal("credential disclosed")
			}
		}
		return code, out.String()
	}
	if code, out := call("saved-key\n", "login", "--with-key-stdin", "--credential-store", "file"); code != 0 {
		t.Fatal(code, out)
	}
	if seen[0] != "saved-key" {
		t.Fatal("login used environment override")
	}
	if code, out := call("rejected-key\n", "login", "--with-key-stdin", "--credential-store", "file"); code != 3 {
		t.Fatal(code, out)
	}
	t.Setenv("MATVENUS_API_KEY", "")
	if code, out := call("", "auth", "status"); code != 0 || !strings.Contains(out, `"credential_source":"file"`) {
		t.Fatal(code, out)
	}
	if seen[len(seen)-1] != "saved-key" {
		t.Fatal("failed login replaced prior key")
	}
	if code, out := call("", "whoami"); code != 0 {
		t.Fatal(code, out)
	}
	t.Setenv("MATVENUS_API_KEY", "environment-key")
	if code, out := call("", "auth", "status"); code != 0 || !strings.Contains(out, `"credential_source":"environment"`) {
		t.Fatal(code, out)
	}
	before := len(seen)
	if code, out := call("", "logout"); code != 0 || !strings.Contains(out, `"environment_override_active":true`) {
		t.Fatal(code, out)
	}
	if len(seen) != before {
		t.Fatal("logout called server")
	}
	t.Setenv("MATVENUS_API_KEY", "")
	if code, out := call("", "auth", "status"); code != 3 {
		t.Fatal(code, out)
	}
	if code, out := call("", "login", "--with-key-stdin"); code != 3 {
		t.Fatal(code, out)
	}
}

type authVault struct {
	data map[string][]byte
	err  error
}

func (v *authVault) Get(_ context.Context, origin, slot string) ([]byte, error) {
	return v.data[origin+"/"+slot], v.err
}
func (v *authVault) Set(_ context.Context, origin, slot string, data []byte) error {
	if v.err != nil {
		return v.err
	}
	v.data[origin+"/"+slot] = append([]byte(nil), data...)
	return nil
}
func (v *authVault) Delete(_ context.Context, origin, slot string) error {
	if v.err != nil {
		return v.err
	}
	delete(v.data, origin+"/"+slot)
	return nil
}

func TestContractDefaultSystemLoginAndFailure(t *testing.T) {
	if runtime.GOOS != "linux" && runtime.GOOS != "darwin" && runtime.GOOS != "windows" {
		t.Skip("Protected metadata unsupported")
	}
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("XDG_CONFIG_HOME", filepath.Join(home, "config"))
	t.Setenv("MATVENUS_API_URL", "")
	t.Setenv("MATVENUS_API_KEY", "environment-key")
	v := &authVault{data: make(map[string][]byte)}
	old := credentialManager
	credentialManager = &credentials.Manager{Vault: v}
	t.Cleanup(func() { credentialManager = old })
	seen := []string{}
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		key := strings.TrimPrefix(r.Header.Get("Authorization"), "Bearer ")
		seen = append(seen, key)
		w.Header().Set("Content-Type", "application/json")
		if key == "rejected-key" {
			w.WriteHeader(401)
			fmt.Fprint(w, `{"code":"AUTH_INVALID","message":"Denied","request_id":"r1"}`)
			return
		}
		fmt.Fprint(w, `{"id":"abcdef00-0000-4000-8000-000000000001","api_key_id":"abcdef00-0000-4000-8000-000000000002","status":"ACTIVE","auth_kind":"key"}`)
	}))
	defer server.Close()
	call := func(input string, args ...string) (int, string) {
		var out, diag bytes.Buffer
		args = append([]string{"--json", "--api-url", server.URL, "--allow-local-http"}, args...)
		code := runInput(context.Background(), args, strings.NewReader(input), &out, &diag)
		for _, secret := range []string{"environment-key", "system-key", "replacement-key", "rejected-key", "backend-secret"} {
			if strings.Contains(out.String()+diag.String(), secret) {
				t.Fatal("credential disclosed")
			}
		}
		return code, out.String()
	}
	if code, out := call("system-key\n", "login", "--with-key-stdin"); code != 0 || !strings.Contains(out, `"credential_source":"system"`) {
		t.Fatal(code, out)
	}
	if seen[0] != "system-key" {
		t.Fatal("login verified environment override")
	}
	if code, out := call("rejected-key\n", "login", "--with-key-stdin"); code != 3 {
		t.Fatal(code, out)
	}
	v.err = errors.New("backend-secret")
	if code, out := call("replacement-key\n", "login", "--with-key-stdin"); code != 2 {
		t.Fatal(code, out)
	}
	t.Setenv("MATVENUS_API_KEY", "")
	if code, out := call("", "auth", "status"); code != 2 {
		t.Fatal("native failure fell back", code, out)
	}
	v.err = nil
	if code, out := call("", "whoami"); code != 0 {
		t.Fatal(code, out)
	}
	if seen[len(seen)-1] != "system-key" {
		t.Fatal("failed login replaced saved credential")
	}
	t.Setenv("MATVENUS_API_KEY", "environment-key")
	if code, out := call("", "auth", "status"); code != 0 || !strings.Contains(out, `"credential_source":"environment"`) {
		t.Fatal(code, out)
	}
	before := len(seen)
	if code, out := call("", "logout"); code != 0 || !strings.Contains(out, `"environment_override_active":true`) {
		t.Fatal(code, out)
	}
	if len(seen) != before || len(v.data) != 0 {
		t.Fatal("logout called server or left native credential")
	}
	t.Setenv("MATVENUS_API_KEY", "")
	if code, out := call("", "auth", "status"); code != 3 {
		t.Fatal(code, out)
	}
}
