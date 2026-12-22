package main

import (
	"bytes"
	"fmt"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"
)

func TestContractSavedConfigAndPrecedence(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("XDG_CONFIG_HOME", filepath.Join(home, "config"))
	t.Setenv("APPDATA", filepath.Join(home, "appdata"))
	t.Setenv("MATVENUS_API_URL", "")
	t.Setenv("MATVENUS_API_KEY", "not-saved-secret")
	calls := 0
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls++
		w.Header().Set("Content-Type", "application/json")
		fmt.Fprint(w, `{"available":"10.00"}`)
	}))
	defer server.Close()
	call := func(args ...string) (int, string) {
		var out, diag bytes.Buffer
		code := run(append([]string{"--json"}, args...), &out, &diag)
		if diag.Len() != 0 {
			t.Fatal(diag.String())
		}
		if strings.Contains(out.String(), "not-saved-secret") {
			t.Fatal("key exposed")
		}
		return code, out.String()
	}
	if code, out := call("config", "set", "api-url", server.URL, "--allow-local-http"); code != 0 {
		t.Fatal(code, out)
	}
	if code, out := call("config", "show"); code != 0 || !strings.Contains(out, `"source":"config"`) {
		t.Fatal(code, out)
	}
	if code, out := call("balance"); code != 0 || !strings.Contains(out, "10.00") {
		t.Fatal(code, out)
	}
	// An HTTP environment override does not inherit another origin's persisted opt-in.
	t.Setenv("MATVENUS_API_URL", server.URL)
	if code, out := call("balance"); code != 2 {
		t.Fatal(code, out)
	}
	if code, out := call("config", "show", "--allow-local-http"); code != 0 || !strings.Contains(out, `"source":"environment"`) {
		t.Fatal(code, out)
	}
	if code, out := call("balance", "--api-url", server.URL, "--allow-local-http"); code != 0 {
		t.Fatal(code, out)
	}
	if calls != 2 {
		t.Fatalf("unexpected network calls %d", calls)
	}
}
