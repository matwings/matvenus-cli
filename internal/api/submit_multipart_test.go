package api

import (
	"bytes"
	"context"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"sync/atomic"
	"testing"

	"github.com/matwings/matvenus-cli/internal/submissions"
)

func TestMultipartSubmissionStreamsSnapshot(t *testing.T) {
	path := filepath.Join(t.TempDir(), "protein α.fasta")
	original := bytes.Repeat([]byte("ACD\n"), 25000)
	if err := os.WriteFile(path, original, 0600); err != nil {
		t.Fatal(err)
	}
	files, err := submissions.SnapshotAttachments(context.Background(), map[string]string{"sequence": path, "second": path})
	if err != nil {
		t.Fatal(err)
	}
	defer submissions.CloseAttachments(files)
	if err := os.WriteFile(path, []byte("replaced"), 0600); err != nil {
		t.Fatal(err)
	}
	var calls atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if calls.Add(1) == 1 {
			if r.Header.Values("Idempotency-Key") != nil {
				t.Error("unexpected default key")
			}
		} else if r.Header.Get("Idempotency-Key") != "stable" {
			t.Error("missing explicit key")
		}
		if r.Method != "POST" || r.URL.Path != "/v1/jobs" || r.Header.Get("X-Matvenus-Client") != "cli" ||
			r.Header.Get("Authorization") != "Bearer secret" || r.ContentLength <= int64(2*len(original)) {
			t.Error("invalid request metadata")
		}
		reader, err := r.MultipartReader()
		if err != nil {
			t.Error(err)
			return
		}
		parts := map[string][]byte{}
		for {
			part, err := reader.NextPart()
			if err == io.EOF {
				break
			}
			if err != nil {
				t.Error(err)
				return
			}
			data, err := io.ReadAll(part)
			if err != nil {
				t.Error(err)
			}
			parts[part.FormName()] = data
			if part.FormName() != "payload" && part.FileName() != "protein α.fasta" {
				t.Error("filename changed")
			}
		}
		if string(parts["payload"]) != `{"parameters":{}}` || !bytes.Equal(parts["sequence"], original) || !bytes.Equal(parts["second"], original) || len(parts) != 3 {
			t.Error("multipart bytes changed")
		}
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(202)
		fmt.Fprint(w, `{"id":"job"}`)
	}))
	defer server.Close()
	client, e := New(server.URL, "secret", "", true)
	if e != nil {
		t.Fatal(e)
	}
	defer client.Close()
	for _, key := range []string{"", "stable"} {
		if _, e := client.SubmitMultipart(context.Background(), []byte(`{"parameters":{}}`), key, files); e != nil {
			t.Fatal(e)
		}
	}
	if calls.Load() != 2 {
		t.Fatal("unexpected submission count")
	}
}
