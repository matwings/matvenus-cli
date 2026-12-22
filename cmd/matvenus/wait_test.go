package main

import (
	"bytes"
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/matwings/matvenus-cli/internal/api"
)

const waitID = "abcdef00-0000-4000-8000-000000000001"

func TestContractWaitTerminal(t *testing.T) {
	for _, status := range []string{"SUCCEEDED", "FAILED", "CANCELLED", "STOPPED"} {
		calls := 0
		server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if r.Method != "GET" || r.URL.Path != "/v1/jobs/"+waitID {
				t.Error("wait changed request")
			}
			calls++
			state := "SUBMITTING"
			if calls == 2 {
				state = status
			}
			w.Header().Set("Content-Type", "application/json")
			fmt.Fprintf(w, `{"id":%q,"status":%q,"stop_reason":"known","final_amount":"0.05","result_available":false}`, waitID, state)
		}))
		client, e := api.New(server.URL, "key", "", true)
		if e != nil {
			t.Fatal(e)
		}
		ctx, cancel := context.WithTimeout(context.Background(), time.Second)
		body, e, code := waitJob(ctx, client, strings.ToUpper(waitID), time.Millisecond)
		cancel()
		client.Close()
		server.Close()
		want := 10
		if status == "SUCCEEDED" {
			want = 0
		}
		if e != nil || code != want || calls != 2 || !strings.Contains(string(body), `"final_amount":"0.05"`) ||
			!strings.Contains(string(body), fmt.Sprintf(`"status":%q`, status)) {
			t.Fatalf("%s %d %v %s", status, code, e, body)
		}
	}
}
func TestContractWaitDeadlineAndRetryAfter(t *testing.T) {
	var calls atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)
		if r.Method != "GET" {
			t.Error("unexpected write")
		}
		w.Header().Set("Content-Type", "application/json")
		w.Header().Set("Retry-After", "3600")
		w.WriteHeader(429)
		fmt.Fprint(w, `{"code":"RATE_LIMITED","message":"Later","request_id":"r1"}`)
	}))
	defer server.Close()
	client, e := api.New(server.URL, "key", "", true)
	if e != nil {
		t.Fatal(e)
	}
	defer client.Close()
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Millisecond)
	defer cancel()
	_, e, code := waitJob(ctx, client, waitID, time.Millisecond)
	if code != 9 || e.JobID != waitID || calls.Load() != 1 {
		t.Fatalf("%d %v calls=%d", code, e, calls.Load())
	}
}
func TestContractWaitInterruptInFlight(t *testing.T) {
	started := make(chan struct{})
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { close(started); <-r.Context().Done() }))
	defer server.Close()
	client, e := api.New(server.URL, "key", "", true)
	if e != nil {
		t.Fatal(e)
	}
	defer client.Close()
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	go func() { <-started; cancel() }()
	_, e, code := waitJob(ctx, client, waitID, time.Millisecond)
	if code != 130 || e.JobID != waitID {
		t.Fatalf("%d %v", code, e)
	}
}
func TestContractWaitRetryAndReject(t *testing.T) {
	for _, mode := range []string{"retry", "forbidden", "wrong_id", "unknown_status"} {
		calls := 0
		server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			calls++
			w.Header().Set("Content-Type", "application/json")
			if mode == "forbidden" {
				w.WriteHeader(403)
				fmt.Fprint(w, `{"code":"FORBIDDEN","message":"Denied"}`)
				return
			}
			if mode == "retry" && calls == 1 {
				w.WriteHeader(503)
				fmt.Fprint(w, `{"code":"UNAVAILABLE","message":"Later"}`)
				return
			}
			id := waitID
			state := "SUCCEEDED"
			if mode == "wrong_id" {
				id = "other"
			}
			if mode == "unknown_status" {
				state = "UNKNOWN"
			}
			fmt.Fprintf(w, `{"id":%q,"status":%q}`, id, state)
		}))
		client, e := api.New(server.URL, "key", "", true)
		if e != nil {
			t.Fatal(e)
		}
		ctx, cancel := context.WithTimeout(context.Background(), time.Second)
		_, _, code := waitJob(ctx, client, waitID, time.Millisecond)
		cancel()
		client.Close()
		server.Close()
		want := 8
		if mode == "retry" {
			want = 0
		}
		if mode == "forbidden" {
			want = 4
		}
		if code != want {
			t.Fatalf("%s %d", mode, code)
		}
		if mode != "retry" && calls != 1 {
			t.Fatal("permanent error retried")
		}
	}
}
func TestContractWaitCommand(t *testing.T) {
	t.Setenv("MATVENUS_API_KEY", "key")
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		fmt.Fprintf(w, `{"id":%q,"status":"FAILED","final_amount":"1.23"}`, waitID)
	}))
	defer server.Close()
	var out, diag bytes.Buffer
	code := run([]string{"--json", "jobs", "wait", waitID, "--timeout", "1s", "--api-url", server.URL, "--allow-local-http"}, &out, &diag)
	if code != 10 || !strings.Contains(out.String(), `"final_amount":"1.23"`) || diag.Len() != 0 {
		t.Fatalf("%d %s", code, out.String())
	}
	for _, args := range [][]string{{"jobs", "wait", waitID, "--timeout", "0s"}, {"balance", "--timeout", "1s"}, {"jobs", "show", waitID, "--timeout", "1s"}} {
		out.Reset()
		if code := run(args, &out, &diag); code != 2 {
			t.Fatalf("%v %d", args, code)
		}
	}
}
