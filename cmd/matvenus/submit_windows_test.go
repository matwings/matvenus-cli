//go:build windows

package main

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

func TestNativeWindowsSubmissionReplay(t *testing.T) {
	if os.Getenv("MATVENUS_TEST_WINDOWS_SUBMISSIONS") != "1" {
		t.Skip("Explicit native Windows submission probe required")
	}
	binary := nativeWindowsCLI(t)
	appdata := filepath.Join(t.TempDir(), "appdata")
	const jobID = "abcdef00-0000-4000-8000-000000000003"
	var posts, gets atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		if r.Method == http.MethodPost {
			if r.Header.Get("Idempotency-Key") != "native-stable-key" {
				t.Error("Retry identity changed")
			}
			if _, err := os.Stat(filepath.Join(appdata, "matvenus", "submissions")); !os.IsNotExist(err) {
				t.Error("unexpected local state")
			}
			body, err := io.ReadAll(r.Body)
			if err != nil || r.Header.Get("X-Matvenus-Client") != "cli" {
				t.Error("invalid request")
			}
			if strings.Contains(string(body), "different") {
				posts.Add(1)
				w.WriteHeader(409)
				fmt.Fprint(w, `{"code":"IDEMPOTENCY_CONFLICT","message":"Changed input","request_id":"trace"}`)
				return
			}
			if posts.Add(1) == 1 {
				conn, _, err := w.(http.Hijacker).Hijack()
				if err != nil {
					t.Error(err)
					return
				}
				conn.Close()
				return // Fixture accepted the Job but drops its receipt.
			}
			w.WriteHeader(202)
		} else {
			gets.Add(1)
		}
		fmt.Fprintf(w, `{"id":%q,"status":"QUEUED"}`, jobID)
	}))
	defer server.Close()
	call := func(input string, expected int) map[string]any {
		ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
		defer cancel()
		cmd := exec.CommandContext(ctx, binary, "--json", "--api-url", server.URL, "--allow-local-http", "jobs", "submit", "--input", "-", "--submission-key", "native-stable-key")
		env := []string{}
		for _, entry := range os.Environ() {
			name, _, _ := strings.Cut(entry, "=")
			if !strings.EqualFold(name, "APPDATA") && !strings.HasPrefix(strings.ToUpper(name), "MATVENUS_") {
				env = append(env, entry)
			}
		}
		cmd.Env = append(env, "APPDATA="+appdata, "MATVENUS_API_KEY=environment-key")
		cmd.Stdin = strings.NewReader(input)
		out, err := cmd.CombinedOutput()
		if strings.Contains(string(out), "environment-key") || strings.Contains(string(out), "private-input") {
			t.Fatal("Private data in native output")
		}
		code := 0
		if err != nil {
			if e, ok := err.(*exec.ExitError); ok {
				code = e.ExitCode()
			} else {
				t.Fatal(err)
			}
		}
		if code != expected {
			t.Fatalf("Native exit %d: %s", code, out)
		}
		var data map[string]any
		if json.Unmarshal(out, &data) != nil {
			t.Fatal("Invalid native JSON")
		}
		return data
	}
	const input = `{"tool_id":"fixture","parameters":{"sequence":"private-input"}}`
	call(input, 8)
	if data := call(input, 0); data["id"] != jobID || posts.Load() != 2 {
		t.Fatal("Restart failed to replay original identity")
	}
	if data := call(`{"tool_id":"fixture","parameters":{"sequence":"different"}}`, 6); data["error"].(map[string]any)["code"] != "IDEMPOTENCY_CONFLICT" || posts.Load() != 3 || gets.Load() != 0 {
		t.Fatal("Conflicting input must be checked by the server")
	}
}
