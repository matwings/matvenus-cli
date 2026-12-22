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

func TestContractSubmissionLostReceiptRecovery(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("XDG_CONFIG_HOME", filepath.Join(home, "config"))
	t.Setenv("APPDATA", filepath.Join(home, "appdata"))
	t.Setenv("MATVENUS_API_KEY", "secret-key-a")
	var posts, gets atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		if r.URL.Path == "/v1/me" {
			account := "abcdef00-0000-4000-8000-000000000001"
			if r.Header.Get("Authorization") == "Bearer secret-other-account" {
				account = "abcdef00-0000-4000-8000-000000000009"
			}
			fmt.Fprintf(w, `{"id":%q,"api_key_id":"abcdef00-0000-4000-8000-000000000002","status":"ACTIVE","auth_kind":"key"}`, account)
			return
		}
		if r.Method == "POST" {
			if r.Header.Get("Idempotency-Key") != "stable-key" {
				t.Error("key changed")
			}
			dir, e := settings.Directory()
			if e != nil {
				t.Error(e)
				return
			}
			records, err := filepath.Glob(filepath.Join(dir, "submissions", "*.intent.json"))
			if err != nil || len(records) != 1 {
				t.Error("identity not persisted before POST")
			}
			for _, path := range records {
				data, _ := os.ReadFile(path)
				if strings.Contains(string(data), "scientific-private") || strings.Contains(string(data), "secret-key") {
					t.Error("sensitive data persisted")
				}
			}
			body, _ := io.ReadAll(r.Body)
			if !bytes.Contains(body, []byte("9007199254740993")) {
				t.Error("number rounded")
			}
			if posts.Add(1) == 1 {
				conn, _, err := w.(http.Hijacker).Hijack()
				if err != nil {
					t.Error(err)
					return
				}
				conn.Close()
				return
			}
			w.WriteHeader(202)
		} else {
			gets.Add(1)
		}
		fmt.Fprint(w, `{"id":"abcdef00-0000-4000-8000-000000000003","status":"QUEUED","final_amount":null}`)
	}))
	defer server.Close()
	input := `{"tool_id":"x","tool_version":"v1","parameters":{"private":"scientific-private","number":9007199254740993}}`
	call := func(raw string, want int) map[string]any {
		t.Helper()
		var out, diag bytes.Buffer
		args := []string{"--json", "--api-url", server.URL, "--allow-local-http", "jobs", "submit", "--input", "-", "--submission-key", "stable-key"}
		code := runInput(context.Background(), args, strings.NewReader(raw), &out, &diag)
		if code != want {
			t.Fatalf("exit %d want %d: %s %s", code, want, &out, &diag)
		}
		if diag.Len() != 0 {
			t.Fatal(diag.String())
		}
		var result map[string]any
		if err := json.Unmarshal(out.Bytes(), &result); err != nil {
			t.Fatal(err)
		}
		return result
	}
	first := call(input, 8)
	if first["error"].(map[string]any)["submission_key"] != "stable-key" {
		t.Fatal(first)
	}
	t.Setenv("MATVENUS_API_KEY", "secret-key-b")
	if recovered := call(input, 0); recovered["submission_key"] != "stable-key" {
		t.Fatal(recovered)
	}
	call(input, 0)
	if posts.Load() != 2 || gets.Load() != 1 {
		t.Fatal(posts.Load(), gets.Load())
	}
	call(strings.Replace(input, "v1", "v2", 1), 6)
	t.Setenv("MATVENUS_API_KEY", "secret-other-account")
	call(input, 6)
	if posts.Load() != 2 || gets.Load() != 1 {
		t.Fatal("conflict issued Job request")
	}
}

func TestContractSubmissionValidationAndStateFailure(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("XDG_CONFIG_HOME", filepath.Join(home, "config"))
	t.Setenv("APPDATA", filepath.Join(home, "appdata"))
	t.Setenv("MATVENUS_API_KEY", "secret-key")
	var calls atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)
		if r.URL.Path != "/v1/me" {
			t.Error("Job request sent without durable identity")
		}
		w.Header().Set("Content-Type", "application/json")
		fmt.Fprint(w, `{"id":"abcdef00-0000-4000-8000-000000000001","api_key_id":"abcdef00-0000-4000-8000-000000000002","status":"ACTIVE","auth_kind":"key"}`)
	}))
	defer server.Close()
	call := func(input string, want int) string {
		t.Helper()
		var out, diag bytes.Buffer
		code := runInput(context.Background(), []string{"--json", "--api-url", server.URL, "--allow-local-http", "jobs", "submit", "--input", "-"}, strings.NewReader(input), &out, &diag)
		if code != want {
			t.Fatal(code, out.String())
		}
		return out.String()
	}
	call(`{"a":1,"a":2}`, 2)
	if calls.Load() != 0 {
		t.Fatal("invalid input issued HTTP")
	}
	dir, e := settings.Directory()
	if e != nil {
		t.Fatal(e)
	}
	if err := os.MkdirAll(dir, 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "submissions"), nil, 0600); err != nil {
		t.Fatal(err)
	}
	output := call(`{"tool_id":"x","parameters":{}}`, 8)
	if !strings.Contains(output, `"submission_key":"cli-`) || calls.Load() != 1 {
		t.Fatal(output, calls.Load())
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
		if r.URL.Path == "/v1/me" {
			fmt.Fprint(w, `{"id":"abcdef00-0000-4000-8000-000000000001","api_key_id":"abcdef00-0000-4000-8000-000000000002","status":"ACTIVE","auth_kind":"key"}`)
			return
		}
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
	records, err := filepath.Glob(filepath.Join(dir, "submissions", "*.intent.json"))
	if err != nil || len(records) != 1 {
		t.Fatal(records, err)
	}
}
