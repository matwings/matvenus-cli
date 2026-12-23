package main

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/matwings/matvenus-cli/internal/settings"
)

func TestContractJobsHelp(t *testing.T) {
	for _, args := range [][]string{{"--help"}, {"--help", "--json"}} {
		var out, diag bytes.Buffer
		if code := run(args, &out, &diag); code != 0 || !strings.Contains(out.String(), "validate") || strings.Contains(strings.ToLower(out.String()), "quotes") {
			t.Fatal(code, out.String())
		}
	}
}

func TestContractJobsValidate(t *testing.T) {
	t.Setenv("MATVENUS_API_KEY", "secret-key")
	var calls atomic.Int32
	const payload = `{"parameters":{"source":{"upload":"part"}},"tool_id":"x"}`
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)
		body, err := io.ReadAll(r.Body)
		if r.Method != "POST" || r.URL.Path != "/v1/jobs/validate" || r.Header.Get("Content-Type") != "application/json" ||
			r.Header.Get("Authorization") != "Bearer secret-key" || r.Header.Get("X-Matvenus-Client") != "cli" ||
			r.Header.Values("Idempotency-Key") != nil || err != nil || string(body) != payload {
			t.Error("expected only the JSON validation request")
		}
		w.Header().Set("Content-Type", "application/json")
		fmt.Fprint(w, `{"validation_status":"PARTIAL","warnings":[{"field":"source"}]}`)
	}))
	defer server.Close()
	file := filepath.Join(t.TempDir(), "request.json")
	if err := os.WriteFile(file, []byte(payload), 0600); err != nil {
		t.Fatal(err)
	}
	args := []string{"--json", "--api-url", server.URL, "--allow-local-http", "jobs", "validate", "--input", file}
	var out, diag bytes.Buffer
	if code := run(args, &out, &diag); code != 0 || !strings.Contains(out.String(), `"validation_status":"PARTIAL"`) || diag.Len() != 0 {
		t.Fatal(code, out.String(), diag.String())
	}
	for _, extra := range [][]string{{"--submission-key", "invalid"}, {"--wait"}, {"--file", "part=secret.dat"}, {"--timeout", "3s"}} {
		out.Reset()
		if code := run(append(args, extra...), &out, &diag); code != 2 {
			t.Fatal(extra, code, out.String())
		}
	}
	if calls.Load() != 1 {
		t.Fatal(calls.Load())
	}
}

func TestContractSubmissionLostReceipt(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("XDG_CONFIG_HOME", filepath.Join(home, "config"))
	t.Setenv("APPDATA", filepath.Join(home, "appdata"))
	t.Setenv("MATVENUS_API_KEY", "secret-key")
	var calls atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)
		body, _ := io.ReadAll(r.Body)
		if r.Method != "POST" || r.URL.Path != "/v1/jobs" || r.Header.Get("X-Matvenus-Client") != "cli" ||
			r.Header.Values("Idempotency-Key") != nil || !bytes.Contains(body, []byte("9007199254740993")) {
			t.Error("unexpected request")
		}
		conn, _, err := w.(http.Hijacker).Hijack()
		if err != nil {
			t.Error(err)
			return
		}
		conn.Close()
	}))
	defer server.Close()
	args := []string{"--json", "--api-url", server.URL, "--allow-local-http", "jobs", "submit", "--input", "-"}
	var out, diag bytes.Buffer
	code := runInput(context.Background(), args, strings.NewReader(`{"tool_id":"x","parameters":{"number":9007199254740993}}`), &out, &diag)
	if code != 8 || calls.Load() != 1 || !strings.Contains(out.String(), "matvenus jobs list") || strings.Contains(out.String(), "submission_key") || !json.Valid(out.Bytes()) || diag.Len() != 0 {
		t.Fatal(code, calls.Load(), out.String(), diag.String())
	}
}

func TestContractSubmissionIgnoresLocalState(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("XDG_CONFIG_HOME", filepath.Join(home, "config"))
	t.Setenv("APPDATA", filepath.Join(home, "appdata"))
	t.Setenv("MATVENUS_API_KEY", "secret-key")
	dir, e := settings.Directory()
	if e != nil {
		t.Fatal(e)
	}
	if err := os.MkdirAll(dir, 0700); err != nil {
		t.Fatal(err)
	}
	legacy := filepath.Join(dir, "submissions")
	if err := os.WriteFile(legacy, []byte("old"), 0600); err != nil {
		t.Fatal(err)
	}
	var calls atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)
		if r.Method != "POST" || r.URL.Path != "/v1/jobs" || r.Header.Get("X-Matvenus-Client") != "cli" {
			t.Error("unexpected request")
		}
		w.Header().Set("Content-Type", "application/json")
		if r.Header.Get("Idempotency-Key") == "batch 1" {
			w.Header().Set("Retry-After", "7")
			w.WriteHeader(409)
			fmt.Fprint(w, `{"code":"REQUEST_IN_PROGRESS","message":"Preparing","request_id":"trace"}`)
			return
		}
		w.WriteHeader(202)
		fmt.Fprint(w, `{"id":"abcdef00-0000-4000-8000-000000000003","status":"QUEUED"}`)
	}))
	defer server.Close()
	call := func(input string, want int, extra ...string) string {
		t.Helper()
		var out, diag bytes.Buffer
		args := []string{"--json", "--api-url", server.URL, "--allow-local-http", "jobs", "submit", "--input", "-"}
		code := runInput(context.Background(), append(args, extra...), strings.NewReader(input), &out, &diag)
		if code != want || !json.Valid(out.Bytes()) || diag.Len() != 0 {
			t.Fatal(code, out.String(), diag.String())
		}
		return out.String()
	}
	call(`{"a":1,"a":2}`, 2)
	const input = `{"tool_id":"x","parameters":{}}`
	for _, badKey := range []string{"", " ", " leading", "trailing ", "inner\ttab", "invalid\r\n", strings.Repeat("a", 256)} {
		call(input, 2, "--submission-key", badKey)
	}
	if calls.Load() != 0 {
		t.Fatal("invalid input issued HTTP")
	}
	if out := call(input, 0); strings.Contains(out, "submission_key") {
		t.Fatal(out)
	}
	const uuid = "88e04fa7-4100-4c9c-b5c0-c473133b59c7"
	if out := call(input, 0, "--submission-key", uuid); !strings.Contains(out, uuid) {
		t.Fatal(out)
	}
	out := call(input, 6, "--submission-key", "batch 1")
	for _, field := range []string{`"code":"REQUEST_IN_PROGRESS"`, `"request_id":"trace"`, `"submission_key":"batch 1"`, `"retry_after_seconds":7`} {
		if !strings.Contains(out, field) {
			t.Fatal(out)
		}
	}
	data, err := os.ReadFile(legacy)
	if calls.Load() != 3 || err != nil || string(data) != "old" {
		t.Fatal("unexpected local or remote state")
	}
}

func TestContractSubmissionInterruptedHTTPPreservesKey(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("XDG_CONFIG_HOME", filepath.Join(home, "config"))
	t.Setenv("APPDATA", filepath.Join(home, "appdata"))
	t.Setenv("MATVENUS_API_KEY", "secret-key")
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		cancel()
	}))
	defer server.Close()
	var out, diag bytes.Buffer
	code := runInput(ctx, []string{"--json", "--api-url", server.URL, "--allow-local-http", "jobs", "submit", "--input", "-", "--submission-key", "interrupted-key"}, strings.NewReader(`{"tool_id":"x","parameters":{}}`), &out, &diag)
	if code != 130 || !strings.Contains(out.String(), `"submission_key":"interrupted-key"`) {
		t.Fatal(code, out.String())
	}
	dir, e := settings.Directory()
	if e != nil {
		t.Fatal(e)
	}
	if _, err := os.Stat(filepath.Join(dir, "submissions")); !os.IsNotExist(err) {
		t.Fatal("submission state created")
	}
}
