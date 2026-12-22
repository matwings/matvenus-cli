package main

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestContractStreamingUpload(t *testing.T) {
	t.Setenv("MATVENUS_API_KEY", "upload-key")
	data := bytes.Repeat([]byte("ACDEFGHIKLMN\n"), 10000)
	path := filepath.Join(t.TempDir(), "蛋白 sample.fasta")
	if err := os.WriteFile(path, data, 0600); err != nil {
		t.Fatal(err)
	}
	for _, mode := range []string{"good", "digest", "size", "status", "lost"} {
		calls := 0
		server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			calls++
			if r.Method != "POST" || r.URL.Path != "/v1/files" || r.Header.Get("Authorization") != "Bearer upload-key" || r.ContentLength <= int64(len(data)) {
				t.Error("upload framing")
			}
			reader, err := r.MultipartReader()
			if err != nil {
				t.Error(err)
				return
			}
			part, err := reader.NextPart()
			if err != nil {
				t.Error(err)
				return
			}
			actual, err := io.ReadAll(part)
			if err != nil || !bytes.Equal(actual, data) || part.FormName() != "file" || part.FileName() != filepath.Base(path) {
				t.Error("upload content/filename")
			}
			if _, err := reader.NextPart(); err != io.EOF {
				t.Error("extra part")
			}
			if mode == "lost" {
				conn, _, err := w.(http.Hijacker).Hijack()
				if err != nil {
					t.Error(err)
					return
				}
				conn.Close()
				return
			}
			digest := sha256.Sum256(actual)
			hash := hex.EncodeToString(digest[:])
			size := len(actual)
			state := "READY"
			if mode == "digest" {
				hash = strings.Repeat("0", 64)
			}
			if mode == "size" {
				size++
			}
			if mode == "status" {
				state = "UPLOADING"
			}
			w.Header().Set("Content-Type", "application/json")
			w.WriteHeader(201)
			fmt.Fprintf(w, `{"id":"abcdef00-0000-4000-8000-000000000001","status":%q,"size_bytes":%d,"sha256":%q}`, state, size, hash)
		}))
		var out, diag bytes.Buffer
		code := run([]string{"--json", "files", "upload", path, "--api-url", server.URL, "--allow-local-http", "--timeout", "2s"}, &out, &diag)
		server.Close()
		want := 8
		if mode == "good" {
			want = 0
		}
		if code != want || calls != 1 || diag.Len() != 0 {
			t.Fatalf("%s %d calls=%d %s", mode, code, calls, out.String())
		}
		if strings.Contains(out.String(), "ACDEFGHIKLMN") || strings.Contains(out.String(), path) {
			t.Fatal("upload diagnostics exposed input")
		}
	}
}
func TestContractUploadRejectsLocalFiles(t *testing.T) {
	t.Setenv("MATVENUS_API_KEY", "key")
	t.Setenv("MATVENUS_API_URL", "https://example.invalid")
	dir := t.TempDir()
	path := filepath.Join(dir, "bad\nname")

	for _, p := range []string{dir, filepath.Join(dir, "absent"), path} {
		var out, diag bytes.Buffer
		if code := run([]string{"--json", "files", "upload", p}, &out, &diag); code != 2 {
			t.Fatalf("%d %s", code, out.String())
		}
	}
}

func TestContractEmptyUpload(t *testing.T) {
	t.Setenv("MATVENUS_API_KEY", "key")
	path := filepath.Join(t.TempDir(), "empty.txt")
	if err := os.WriteFile(path, nil, 0600); err != nil {
		t.Fatal(err)
	}
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		reader, err := r.MultipartReader()
		if err != nil {
			t.Error(err)
			return
		}
		part, err := reader.NextPart()
		if err != nil {
			t.Error(err)
			return
		}
		body, err := io.ReadAll(part)
		if err != nil || len(body) != 0 {
			t.Error("not empty")
		}
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(201)
		fmt.Fprint(w, `{"id":"abcdef00-0000-4000-8000-000000000001","status":"READY","size_bytes":0,"sha256":"e3b0c44298fc1c149afbf4c8996fb92427ae41e4649b934ca495991b7852b855"}`)
	}))
	defer server.Close()
	var out, diag bytes.Buffer
	if code := run([]string{"--json", "files", "upload", path, "--api-url", server.URL, "--allow-local-http"}, &out, &diag); code != 0 {
		t.Fatalf("%d %s", code, out.String())
	}
}
