package main

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
)

func TestContractSubmitWaitKeepsIdentity(t *testing.T) {
	const jobID = "abcdef00-0000-4000-8000-000000000003"
	for _, tc := range []struct {
		name, status string
		exit         int
	}{
		{"success", "SUCCEEDED", 0}, {"unkeyed", "SUCCEEDED", 0}, {"failed", "FAILED", 10}, {"stopped", "STOPPED", 10}, {"cancelled", "CANCELLED", 10}, {"timeout", "QUEUED", 9}, {"interrupt", "RUNNING", 130},
	} {
		t.Run(tc.name, func(t *testing.T) {
			home := t.TempDir()
			t.Setenv("HOME", home)
			t.Setenv("XDG_CONFIG_HOME", filepath.Join(home, "config"))
			t.Setenv("APPDATA", filepath.Join(home, "appdata"))
			t.Setenv("MATVENUS_API_KEY", "secret-key")
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			var posts, reads atomic.Int32
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				w.Header().Set("Content-Type", "application/json")
				switch {
				case r.URL.Path == "/v1/me":
					fmt.Fprint(w, `{"id":"abcdef00-0000-4000-8000-000000000001","api_key_id":"abcdef00-0000-4000-8000-000000000002","status":"ACTIVE","auth_kind":"key"}`)
				case r.URL.Path == "/v1/jobs" && r.Method == "POST":
					posts.Add(1)
					w.WriteHeader(202)
					fmt.Fprintf(w, `{"id":%q,"status":"QUEUED"}`, jobID)
				case r.URL.Path == "/v1/jobs/"+jobID && r.Method == "GET":
					reads.Add(1)
					if tc.name == "interrupt" {
						cancel()
						return
					}
					fmt.Fprintf(w, `{"id":%q,"status":%q,"final_amount":"0.15","stop_reason":"retained","large":9007199254740993}`, jobID, tc.status)
				default:
					t.Error("unexpected request", r.Method, r.URL.Path)
					w.WriteHeader(500)
				}
			}))
			defer server.Close()
			timeout := "10s"
			if tc.name == "timeout" {
				// Allow the first status request and expire before the next poll.
				timeout = "1s"
			}
			var out, diag bytes.Buffer
			args := []string{"--json", "--api-url", server.URL, "--allow-local-http", "jobs", "submit", "--input", "-", "--wait", "--timeout", timeout}
			if tc.name != "unkeyed" {
				args = append(args, "--submission-key", "wait-key")
			}
			code := runInput(ctx, args, strings.NewReader(`{"tool_id":"x","parameters":{}}`), &out, &diag)
			if code != tc.exit || diag.Len() != 0 {
				t.Fatal(code, out.String(), diag.String())
			}
			var result map[string]json.RawMessage
			if err := json.Unmarshal(out.Bytes(), &result); err != nil {
				t.Fatal(err)
			}
			if code == 9 || code == 130 {
				if !bytes.Contains(result["error"], []byte(`"job_id":"`+jobID+`"`)) || !bytes.Contains(result["error"], []byte(`"submission_key":"wait-key"`)) {
					t.Fatal(out.String())
				}
				if !bytes.Contains(result["error"], []byte("Local wait")) {
					t.Fatal("wait error replaced", out.String())
				}
			} else {
				expectedKey := `"wait-key"`
				if tc.name == "unkeyed" {
					expectedKey = ""
				}
				if string(result["submission_key"]) != expectedKey || string(result["large"]) != "9007199254740993" || string(result["final_amount"]) != `"0.15"` || string(result["stop_reason"]) != `"retained"` {
					t.Fatal(out.String())
				}
			}
			if posts.Load() != 1 || reads.Load() != 1 {
				t.Fatal("unexpected write/read count", posts.Load(), reads.Load())
			}
		})
	}
}

func TestContractSubmitWaitFlagScope(t *testing.T) {
	for _, args := range [][]string{{"--wait"}, {"whoami", "--wait"}, {"jobs", "list", "--wait"}, {"jobs", "wait", "abcdef00-0000-4000-8000-000000000003", "--wait"}, {"jobs", "submit", "--input", "-", "--timeout", "1s"}, {"jobs", "submit", "--input", "-", "--wait", "--wait"}} {
		var out, diag bytes.Buffer
		if code := runInput(context.Background(), append([]string{"--json"}, args...), strings.NewReader("{}"), &out, &diag); code != 2 {
			t.Fatal(args, code, out.String())
		}
	}
}
