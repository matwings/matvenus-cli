package main

import (
	"bytes"
	"encoding/json"
	"encoding/pem"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestContractReads(t *testing.T) {
	t.Setenv("MATVENUS_API_KEY", "test-secret")
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer test-secret" {
			t.Error("missing auth")
		}
		if r.URL.Path == "/v1/usage" && (r.URL.Query().Get("limit") != "2" || r.URL.Query().Get("tool_id") != "a&b") {
			t.Error("query not encoded")
		}
		w.Header().Set("Content-Type", "application/json")
		fmt.Fprint(w, `{"amount":"0.05","final_amount":null,"sequence":9007199254740993}`)
	}))
	defer server.Close()
	t.Setenv("MATVENUS_API_URL", server.URL)
	for _, cmd := range []string{"whoami", "balance", "usage"} {
		args := []string{cmd, "--json", "--allow-local-http"}
		if cmd == "usage" {
			args = append(args, "--limit", "2", "--tool-id", "a&b")
		}
		var out, diag bytes.Buffer
		if code := run(args, &out, &diag); code != 0 {
			t.Fatalf("%s: %d %s", cmd, code, out.String())
		}
		if !strings.Contains(out.String(), `"sequence":9007199254740993`) || !strings.Contains(out.String(), `"amount":"0.05"`) || diag.Len() != 0 {
			t.Fatal(out.String(), diag.String())
		}
	}
}
func TestContractErrors(t *testing.T) {
	t.Setenv("MATVENUS_API_KEY", "test-secret")
	for status, exit := range map[int]int{401: 3, 403: 4, 404: 5, 410: 5, 409: 6, 413: 6, 422: 6, 429: 7, 503: 7} {
		t.Run(fmt.Sprint(status), func(t *testing.T) {
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				w.Header().Set("Content-Type", "application/json")
				w.WriteHeader(status)
				fmt.Fprint(w, `{"code":"REJECTED","message":"test-secret denied","request_id":"req-1"}`)
			}))
			defer server.Close()
			var out, diag bytes.Buffer
			if got := run([]string{"--json", "balance", "--api-url", server.URL, "--allow-local-http"}, &out, &diag); got != exit {
				t.Fatalf("exit %d want %d: %s", got, exit, out.String())
			}
			if !json.Valid(out.Bytes()) || strings.Contains(out.String(), "test-secret") || !strings.Contains(out.String(), "req-1") || diag.Len() != 0 {
				t.Fatal(out.String())
			}
		})
	}
}
func TestContractRejectsLocally(t *testing.T) {
	testRoot := t.TempDir()
	t.Setenv("HOME", testRoot)
	t.Setenv("XDG_CONFIG_HOME", filepath.Join(testRoot, "config"))
	t.Setenv("APPDATA", filepath.Join(testRoot, "appdata"))
	t.Setenv("MATVENUS_API_KEY", "")
	t.Setenv("MATVENUS_API_URL", "https://example.invalid")
	cases := []struct {
		args []string
		exit int
	}{
		{[]string{"balance", "--json"}, 3},
		{[]string{"usage", "--limit", "101", "--json"}, 2},
		{[]string{"usage", "--offset", "-1", "--json"}, 2},
		{[]string{"balance", "--api-key", "secret", "--json"}, 2},
		{[]string{"balance", "--api-url", "http://example.invalid", "--allow-local-http", "--json"}, 2},
		{[]string{"balance", "--api-url", "https://secret@example.invalid", "--json"}, 2},
		{[]string{"balance", "--limit", "2", "--json"}, 2},
	}
	for _, c := range cases {
		var out, diag bytes.Buffer
		if got := run(c.args, &out, &diag); got != c.exit || !json.Valid(out.Bytes()) || diag.Len() != 0 {
			t.Fatalf("%v: %d %s", c.args, got, out.String())
		}
	}
}
func TestContractRedirectAndMalformedResponses(t *testing.T) {
	t.Setenv("MATVENUS_API_KEY", "test-secret")
	reached := false
	target := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { reached = true }))
	defer target.Close()
	for _, kind := range []string{"redirect", "html", "array", "trailing", "oversize"} {
		t.Run(kind, func(t *testing.T) {
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				w.Header().Set("Content-Type", "application/json")
				switch kind {
				case "redirect":
					http.Redirect(w, r, target.URL, 302)
				case "html":
					w.Header().Set("Content-Type", "text/html")
					fmt.Fprint(w, "secret page")
				case "array":
					fmt.Fprint(w, "[]")
				case "trailing":
					fmt.Fprint(w, "{} {}")
				case "oversize":
					fmt.Fprint(w, `{"data":"`+strings.Repeat("a", 4<<20)+`"}`)
				}
			}))
			defer server.Close()
			var out, diag bytes.Buffer
			if code := run([]string{"--json", "balance", "--api-url", server.URL, "--allow-local-http"}, &out, &diag); code != 8 {
				t.Fatalf("%d %s", code, out.String())
			}
			if reached {
				t.Fatal("followed redirect")
			}
		})
	}
}
func TestContractUntrustedTLS(t *testing.T) {
	t.Setenv("MATVENUS_API_KEY", "test-secret")
	server := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { t.Error("untrusted request reached handler") }))
	defer server.Close()
	var out, diag bytes.Buffer
	if code := run([]string{"--json", "balance", "--api-url", server.URL}, &out, &diag); code != 8 {
		t.Fatalf("%d %s", code, out.String())
	}
}

func TestContractExplicitCA(t *testing.T) {
	t.Setenv("MATVENUS_API_KEY", "test-secret")
	server := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		fmt.Fprint(w, `{"available":"10.00"}`)
	}))
	defer server.Close()
	ca := filepath.Join(t.TempDir(), "ca.pem")
	if err := os.WriteFile(ca, pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: server.Certificate().Raw}), 0600); err != nil {
		t.Fatal(err)
	}
	var out, diag bytes.Buffer
	if code := run([]string{"--json", "balance", "--api-url", server.URL, "--ca-file", ca}, &out, &diag); code != 0 {
		t.Fatalf("%d %s", code, out.String())
	}
}

func TestContractToolDiscovery(t *testing.T) {
	t.Setenv("MATVENUS_API_KEY", "tool-reader")
	contract := `{"tool_id":"fold","version":"v&1","parameter_schema":{"type":"object"},"result_schema":{"type":"object"},"limits":{"max_input_bytes":9007199254740993}}`
	tool := `{"contract":` + contract + `,"price":{"rate":"0.0100"}}`
	requests := 0
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		requests++
		if r.Header.Get("Authorization") != "Bearer tool-reader" {
			t.Error("missing credential")
		}
		w.Header().Set("Content-Type", "application/json")
		if r.URL.Path == "/v1/tools" {
			if r.URL.Query().Get("limit") != "1" {
				t.Error("limit")
			}
			if r.URL.Query().Get("offset") == "0" {
				fmt.Fprint(w, "["+tool+"]")
			} else {
				fmt.Fprint(w, "[]")
			}
			return
		}
		if r.URL.Path != "/v1/tools/fold" || r.URL.Query().Get("version") != "v&1" {
			t.Error("wrong tool/version")
		}
		fmt.Fprint(w, tool)
	}))
	defer server.Close()
	cases := []struct {
		args     []string
		contains string
	}{
		{[]string{"tools", "list", "--limit", "1"}, `"next_offset":1`},
		{[]string{"tools", "list", "--limit", "1", "--offset", "1"}, `"next_offset":null`},
		{[]string{"tools", "show", "fold", "--tool-version", "v&1"}, `"rate":"0.0100"`},
		{[]string{"tools", "schema", "fold", "--tool-version", "v&1"}, `"max_input_bytes":9007199254740993`},
	}
	for _, c := range cases {
		var out, diag bytes.Buffer
		args := append(c.args, "--json", "--api-url", server.URL, "--allow-local-http")
		if code := run(args, &out, &diag); code != 0 || !strings.Contains(out.String(), c.contains) {
			t.Fatalf("%v: %d %s", c.args, code, out.String())
		}
	}
	if requests != 4 {
		t.Fatalf("unexpected automatic requests: %d", requests)
	}
	for _, args := range [][]string{{"tools"}, {"tools", "show", "../me"}, {"tools", "list", "--tool-version", "v1"}, {"tools", "show", "fold", "--offset", "1"}, {"usage", "--tool-version", "v1"}} {
		var out, diag bytes.Buffer
		if code := run(append(args, "--json"), &out, &diag); code != 2 {
			t.Fatalf("%v: %d", args, code)
		}
	}
}

func TestContractMalformedTools(t *testing.T) {
	t.Setenv("MATVENUS_API_KEY", "reader")
	for _, test := range []struct {
		args []string
		body string
	}{
		{[]string{"tools", "list"}, `{}`},
		{[]string{"tools", "list", "--limit", "1"}, `[{},{}]`},
		{[]string{"tools", "schema", "fold"}, `{"contract":null}`},
		{[]string{"tools", "schema", "fold"}, `{}`},
	} {
		server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("Content-Type", "application/json")
			fmt.Fprint(w, test.body)
		}))
		var out, diag bytes.Buffer
		code := run(append(test.args, "--json", "--api-url", server.URL, "--allow-local-http"), &out, &diag)
		server.Close()
		if code != 8 {
			t.Fatalf("%v: %d %s", test.args, code, out.String())
		}
	}
}

func TestContractJobLifecycleCommands(t *testing.T) {
	t.Setenv("MATVENUS_API_KEY", "job-reader")
	id := "00000000-0000-4000-8000-000000000001"
	calls := []string{}
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls = append(calls, r.Method+" "+r.URL.Path)
		if r.Header.Get("Authorization") != "Bearer job-reader" {
			t.Error("missing auth")
		}
		w.Header().Set("Content-Type", "application/json")
		switch {
		case r.Method == "DELETE":
			w.WriteHeader(204)
		case strings.HasSuffix(r.URL.Path, "/cancel"):
			if r.Method != "POST" {
				t.Error("cancel method")
			}
			w.WriteHeader(202)
			fmt.Fprint(w, `{"status":"RUNNING","cancel_requested":true,"final_amount":null,"held_amount":"1.00"}`)
		case r.URL.Path == "/v1/jobs":
			if r.URL.Query().Get("status") != "FAILED" || r.URL.Query().Get("limit") != "2" {
				t.Error("filters")
			}
			fmt.Fprint(w, `[{"status":"FAILED","final_amount":"0.00"}]`)
		case strings.HasSuffix(r.URL.Path, "/result"):
			fmt.Fprint(w, `[{"hits":[],"number":9007199254740993}]`)
		default:
			fmt.Fprint(w, `{"status":"FAILED","stop_reason":"tool_error","final_amount":"0.00"}`)
		}
	}))
	defer server.Close()
	for _, c := range []struct {
		args []string
		want string
	}{
		{[]string{"jobs", "list", "--status", "FAILED", "--limit", "2"}, `"next_offset":null`},
		{[]string{"jobs", "show", id}, `"status":"FAILED"`},
		{[]string{"jobs", "result", id}, `"number":9007199254740993`},
		{[]string{"jobs", "cancel", id}, `"status":"RUNNING"`},
		{[]string{"jobs", "delete-result", id}, `"deleted":true`},
	} {
		var out, diag bytes.Buffer
		code := run(append(c.args, "--json", "--api-url", server.URL, "--allow-local-http"), &out, &diag)
		if code != 0 || !strings.Contains(out.String(), c.want) || diag.Len() != 0 {
			t.Fatalf("%v: %d %s", c.args, code, out.String())
		}
	}
	if len(calls) != 5 {
		t.Fatalf("unexpected retry: %v", calls)
	}
	for _, args := range [][]string{{"jobs", "show", "../../me"}, {"jobs", "cancel", id, "--limit", "1"}, {"jobs", "list", "--tool-version", "x"}, {"usage", "--status", "FAILED"}, {"jobs", "submit", id}} {
		var out, diag bytes.Buffer
		if code := run(append(args, "--json"), &out, &diag); code != 2 {
			t.Fatalf("%v: %d", args, code)
		}
	}
}
func TestContractJobResultGoneAndCancelReceiptLoss(t *testing.T) {
	t.Setenv("MATVENUS_API_KEY", "job-key")
	id := "00000000-0000-4000-8000-000000000001"
	for _, action := range []string{"result", "cancel", "delete-result"} {
		calls := 0
		server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			calls++
			if action == "cancel" {
				conn, _, err := w.(http.Hijacker).Hijack()
				if err != nil {
					t.Error(err)
					return
				}
				conn.Close()
				return
			}
			w.Header().Set("Content-Type", "application/json")
			w.WriteHeader(410)
			fmt.Fprint(w, `{"code":"RESULT_EXPIRED","message":"Result expired","request_id":"r1"}`)
		}))
		var out, diag bytes.Buffer
		code := run([]string{"--json", "jobs", action, id, "--api-url", server.URL, "--allow-local-http"}, &out, &diag)
		server.Close()
		want := 5
		if action == "cancel" {
			want = 8
		}
		if code != want || calls != 1 {
			t.Fatalf("%s %d calls=%d %s", action, code, calls, out.String())
		}
		if action == "cancel" && !strings.Contains(out.String(), "unknown") {
			t.Fatal("missing unknown outcome", out.String())
		}
	}
}

func TestContractFileMetadataAndQuote(t *testing.T) {
	t.Setenv("MATVENUS_API_KEY", "file-key")
	id := "00000000-0000-4000-8000-000000000001"
	calls := 0
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls++
		if r.Header.Get("Authorization") != "Bearer file-key" {
			t.Error("auth")
		}
		w.Header().Set("Content-Type", "application/json")
		switch r.URL.Path {
		case "/v1/quotes":
			if r.Method != "POST" || r.Header.Get("Content-Type") != "application/json" {
				t.Error("quote method/type")
			}
			var body map[string]string
			if json.NewDecoder(r.Body).Decode(&body) != nil || body["tool_id"] != "fold" || body["tool_version"] != "v&1" || len(body) != 2 {
				t.Error("quote payload", body)
			}
			w.WriteHeader(201)
			fmt.Fprint(w, `{"id":"quote-id","price":{"rate":"0.000125"},"effective_max_amount":"500.00"}`)
		case "/v1/files":
			if r.URL.Query().Get("status") != "READY" || r.URL.Query().Get("limit") != "1" {
				t.Error("file filters")
			}
			fmt.Fprint(w, `[{"id":"`+id+`","status":"READY","size_bytes":9007199254740993}]`)
		case "/v1/files/" + id:
			if r.Method == "DELETE" {
				fmt.Fprint(w, `{"id":"`+id+`","status":"DELETED"}`)
			} else {
				fmt.Fprint(w, `{"id":"`+id+`","status":"READY"}`)
			}
		default:
			t.Error("unexpected path", r.URL.Path)
		}
	}))
	defer server.Close()
	for _, c := range []struct {
		args []string
		want string
	}{
		{[]string{"files", "list", "--status", "READY", "--limit", "1"}, `"size_bytes":9007199254740993`},
		{[]string{"files", "show", id}, `"status":"READY"`},
		{[]string{"files", "delete", id}, `"status":"DELETED"`},
		{[]string{"quotes", "create", "fold", "--tool-version", "v&1"}, `"rate":"0.000125"`},
	} {
		var out, diag bytes.Buffer
		code := run(append(c.args, "--json", "--api-url", server.URL, "--allow-local-http"), &out, &diag)
		if code != 0 || !strings.Contains(out.String(), c.want) || diag.Len() != 0 {
			t.Fatalf("%v %d %s", c.args, code, out.String())
		}
	}
	if calls != 4 {
		t.Fatal("unexpected retries", calls)
	}
	for _, args := range [][]string{{"files", "show", "../me"}, {"files", "delete", id, "--status", "READY"}, {"quotes", "create", "fold", "--limit", "1"}, {"quotes", "create", "fold", "--max-amount", "1000"}, {"quotes", "create", "../files"}} {
		var out, diag bytes.Buffer
		if code := run(args, &out, &diag); code != 2 {
			t.Fatalf("%v %d", args, code)
		}
	}
}
func TestContractPinnedFileDelete(t *testing.T) {
	t.Setenv("MATVENUS_API_KEY", "file-key")
	calls := 0
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls++
		if r.Method != "DELETE" {
			t.Error("wrong method")
		}
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(409)
		fmt.Fprint(w, `{"code":"FILE_IN_USE","message":"File is in use","request_id":"r-pinned"}`)
	}))
	defer server.Close()
	var out, diag bytes.Buffer
	code := run([]string{"--json", "files", "delete", "00000000-0000-4000-8000-000000000001", "--api-url", server.URL, "--allow-local-http"}, &out, &diag)
	if code != 6 || calls != 1 || !strings.Contains(out.String(), "FILE_IN_USE") || !strings.Contains(out.String(), "r-pinned") {
		t.Fatalf("%d %s", code, out.String())
	}
}
func TestLicenseAndNoticesOutput(t *testing.T) {
	for _, args := range [][]string{{"license"}, {"--license"}} {
		var out, diag bytes.Buffer
		if code := run(args, &out, &diag); code != 0 || !strings.Contains(out.String(), "MIT License") || diag.Len() != 0 {
			t.Fatalf("%v: %d %q %q", args, code, out.String(), diag.String())
		}
	}
	for _, args := range [][]string{{"notices"}, {"--notices"}} {
		var out, diag bytes.Buffer
		if code := run(args, &out, &diag); code != 0 || !strings.Contains(out.String(), "Apache License") || !strings.Contains(out.String(), "godbus/dbus") || diag.Len() != 0 {
			t.Fatalf("%v: %d %q %q", args, code, out.String(), diag.String())
		}
	}
	var out, diag bytes.Buffer
	if code := run([]string{"--json", "license"}, &out, &diag); code != 0 || diag.Len() != 0 {
		t.Fatalf("json license: %d %q %q", code, out.String(), diag.String())
	}
	var licensePayload struct {
		Name    string `json:"name"`
		License string `json:"license"`
		Text    string `json:"text"`
	}
	if err := json.Unmarshal(out.Bytes(), &licensePayload); err != nil || licensePayload.Name != "matvenus" || licensePayload.License != "MIT" || !strings.Contains(licensePayload.Text, "MIT License") {
		t.Fatalf("invalid json license: %v %q", err, out.String())
	}
	out.Reset()
	diag.Reset()
	if code := run([]string{"--json", "notices"}, &out, &diag); code != 0 || diag.Len() != 0 {
		t.Fatalf("json notices: %d %q %q", code, out.String(), diag.String())
	}
	var noticesPayload struct {
		Name    string `json:"name"`
		Notices string `json:"notices"`
	}
	if err := json.Unmarshal(out.Bytes(), &noticesPayload); err != nil || noticesPayload.Name != "matvenus" || !strings.Contains(noticesPayload.Notices, "ebitengine/purego") {
		t.Fatalf("invalid json notices: %v %q", err, out.String())
	}
	out.Reset()
	diag.Reset()
	if code := run([]string{"license", "extra"}, &out, &diag); code != 2 {
		t.Fatalf("unexpected exit for extra arg: %d", code)
	}
}
