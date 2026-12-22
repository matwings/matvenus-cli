package main

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestContractVerifiedDownload(t *testing.T) {
	t.Setenv("MATVENUS_API_KEY", "download-key")
	data := []byte("public synthetic sequence\n")
	digest := sha256.Sum256(data)
	id := "abcdef00-0000-4000-8000-000000000001"
	for _, mode := range []string{"good", "digest", "length", "race", "redirect", "insecure", "existing", "truncated", "overlong"} {
		dir := t.TempDir()
		output := filepath.Join(dir, "蛋白 sample.fasta")
		objectCalls := 0
		object := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			objectCalls++
			if r.Header.Get("Authorization") != "" || r.Header.Get("Cookie") != "" || r.Header.Get("Referer") != "" {
				t.Error("credentials forwarded")
			}
			if mode == "race" {
				if err := os.WriteFile(output, []byte("existing"), 0600); err != nil {
					t.Error(err)
				}
			}
			if mode == "redirect" {
				w.Header().Set("Location", "https://example.invalid/leak")
				w.WriteHeader(302)
				return
			}
			if mode == "digest" {
				fmt.Fprint(w, strings.Repeat("x", len(data)))
				return
			}
			if mode == "truncated" {
				w.Header().Set("Content-Length", fmt.Sprint(len(data)))
				fmt.Fprint(w, "short")
				return
			}
			if mode == "overlong" {
				w.(http.Flusher).Flush()
				w.Write(append(data, 'x'))
				return
			}
			if mode == "length" {
				fmt.Fprint(w, "short")
				return
			}
			w.Write(data)
		}))
		apiCalls := 0
		server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			apiCalls++
			if r.Header.Get("Authorization") != "Bearer download-key" {
				t.Error("missing API key")
			}
			if strings.HasSuffix(r.URL.Path, "/content") {
				target := object.URL + "?signature=private-ticket"
				if mode == "insecure" {
					target = "http://example.invalid/object"
				}
				w.Header().Set("Location", target)
				w.WriteHeader(307)
				return
			}
			w.Header().Set("Content-Type", "application/json")
			fmt.Fprintf(w, `{"id":%q,"status":"READY","size_bytes":%d,"sha256":%q,"filename":"../../unsafe"}`, id, len(data), hex.EncodeToString(digest[:]))
		}))
		if mode == "existing" {
			if err := os.WriteFile(output, []byte("existing"), 0600); err != nil {
				t.Fatal(err)
			}
		}
		var out, diag bytes.Buffer
		code := run([]string{"--json", "files", "download", id, "--output", output, "--api-url", server.URL, "--allow-local-http", "--timeout", "2s"}, &out, &diag)
		server.Close()
		object.Close()
		want := 8
		if mode == "good" {
			want = 0
		}
		if mode == "existing" {
			want = 2
		}
		if code != want || diag.Len() != 0 {
			t.Fatalf("%s %d %s", mode, code, out.String())
		}
		if strings.Contains(out.String(), "private-ticket") || strings.Contains(out.String(), "download-key") {
			t.Fatal("sensitive output")
		}
		entries, err := os.ReadDir(dir)
		if err != nil {
			t.Fatal(err)
		}
		for _, entry := range entries {
			if strings.HasPrefix(entry.Name(), ".matvenus") {
				t.Fatal("temporary file leaked")
			}
		}
		received, err := os.ReadFile(output)
		switch mode {
		case "good":
			if err != nil || !bytes.Equal(received, data) {
				t.Fatal("incorrect installed content")
			}
		case "race", "existing":
			if err != nil || string(received) != "existing" {
				t.Fatal("existing file changed")
			}
		default:
			if !os.IsNotExist(err) {
				t.Fatal("unverified file installed")
			}
		}
		if mode == "existing" && apiCalls != 0 {
			t.Fatal("existing destination contacted API")
		}
		if mode == "insecure" && objectCalls != 0 {
			t.Fatal("unsafe target requested")
		}
	}
}
func TestContractDownloadArguments(t *testing.T) {
	for _, args := range [][]string{{"files", "download", "abcdef00-0000-4000-8000-000000000001"}, {"balance", "--output", "x"}, {"files", "list", "--output", "x"}} {
		var out, diag bytes.Buffer
		if code := run(args, &out, &diag); code != 2 {
			t.Fatalf("%v %d", args, code)
		}
	}
}

func TestContractDownloadPreservesSymlink(t *testing.T) {
	t.Setenv("MATVENUS_API_KEY", "key")
	t.Setenv("MATVENUS_API_URL", "https://example.invalid")
	dir := t.TempDir()
	target := filepath.Join(dir, "target")
	output := filepath.Join(dir, "link")
	if err := os.WriteFile(target, []byte("keep"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(target, output); err != nil {
		t.Skip("Symlink creation unavailable on this host")
	}
	var out, diag bytes.Buffer
	code := run([]string{"--json", "files", "download", "abcdef00-0000-4000-8000-000000000001", "--output", output}, &out, &diag)
	if code != 2 {
		t.Fatalf("%d %s", code, out.String())
	}
	info, err := os.Lstat(output)
	if err != nil || info.Mode()&os.ModeSymlink == 0 {
		t.Fatal("symlink replaced")
	}
	data, err := os.ReadFile(target)
	if err != nil || string(data) != "keep" {
		t.Fatal("symlink target changed")
	}
}

func TestContractJobOutputSelection(t *testing.T) {
	t.Setenv("MATVENUS_API_KEY", "key")
	jobID := "abcdef00-0000-4000-8000-000000000001"
	fileID := "abcdef00-0000-4000-8000-000000000002"
	otherID := "abcdef00-0000-4000-8000-000000000003"
	digest := sha256.Sum256([]byte("x"))
	for _, mode := range []string{"single", "selected", "ambiguous", "undeclared", "empty", "wrong_job", "invalid_file"} {
		files := []string{fileID}
		returnedJob := jobID
		if mode == "selected" || mode == "ambiguous" {
			files = append(files, otherID)
		}
		if mode == "empty" {
			files = nil
		}
		if mode == "wrong_job" {
			returnedJob = otherID
		}
		if mode == "invalid_file" {
			files = []string{"../private"}
		}
		fileReads := 0
		var server *httptest.Server
		server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if r.URL.Path == "/object" {
				if r.Header.Get("Authorization") != "" {
					t.Error("forwarded credential")
				}
				fmt.Fprint(w, "x")
				return
			}
			if r.Header.Get("Authorization") != "Bearer key" {
				t.Error("missing API credential")
			}
			w.Header().Set("Content-Type", "application/json")
			if strings.HasPrefix(r.URL.Path, "/v1/jobs/") {
				json.NewEncoder(w).Encode(map[string]any{"id": returnedJob, "output_files": files})
				return
			}
			fileReads++
			if strings.HasSuffix(r.URL.Path, "/content") {
				w.Header().Set("Location", server.URL+"/object")
				w.WriteHeader(307)
				return
			}
			fmt.Fprintf(w, `{"id":%q,"status":"READY","size_bytes":1,"sha256":%q}`, fileID, hex.EncodeToString(digest[:]))
		}))
		output := filepath.Join(t.TempDir(), "result.txt")
		args := []string{"--json", "jobs", "download", jobID, "--output", output, "--api-url", server.URL, "--allow-local-http"}
		if mode == "selected" {
			args = append(args, "--file-id", fileID)
		}
		if mode == "undeclared" {
			args = append(args, "--file-id", otherID)
		}
		var out, diag bytes.Buffer
		code := run(args, &out, &diag)
		server.Close()
		want := 5
		switch mode {
		case "single", "selected":
			want = 0
		case "ambiguous":
			want = 2
		case "wrong_job", "invalid_file":
			want = 8
		}
		if code != want {
			t.Fatalf("%s %d %s", mode, code, out.String())
		}
		if want != 0 && fileReads != 0 {
			t.Fatal("unselected file fetched")
		}
		if want == 0 {
			b, err := os.ReadFile(output)
			if err != nil || string(b) != "x" {
				t.Fatal("downloaded wrong output")
			}
		}
	}
}
