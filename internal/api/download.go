package api

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"io"
	"net"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"strings"
)

// Download installs a verified file using an exclusive hard link in an opened
// output directory. Neither existing files nor destination symlinks are replaced.
func (c *Client) Download(ctx context.Context, id, output string) (json.RawMessage, *Error) {
	dir, name := filepath.Split(output)
	if dir == "" {
		dir = "."
	}
	if name == "" || name == "." || name == ".." {
		return nil, Local("CLI_FILE_ERROR", "Choose an explicit output filename", 2)
	}
	root, err := os.OpenRoot(dir)
	if err != nil {
		return nil, Local("CLI_FILE_ERROR", "Cannot open output directory", 2)
	}
	defer root.Close()
	if _, err := root.Lstat(name); err == nil || !os.IsNotExist(err) {
		return nil, Local("CLI_FILE_EXISTS", "Output already exists or cannot be inspected", 2)
	}
	path := "/v1/files/" + id
	data, e := c.RequestContext(ctx, http.MethodGet, path, nil)
	if e != nil {
		return nil, e
	}
	var meta struct {
		ID     string `json:"id"`
		Status string `json:"status"`
		Size   *int64 `json:"size_bytes"`
		SHA256 string `json:"sha256"`
	}
	if json.Unmarshal(data, &meta) != nil || !strings.EqualFold(meta.ID, id) || meta.Status != "READY" || meta.Size == nil || *meta.Size < 0 || *meta.Size == 1<<63-1 || !regexp.MustCompile(`^[0-9a-f]{64}$`).MatchString(meta.SHA256) {
		return nil, Local("CLI_PROTOCOL_ERROR", "File metadata is not a valid READY receipt", 8)
	}
	u := *c.base
	u.Path = path + "/content"
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, u.String(), nil)
	if err != nil {
		return nil, Local("CLI_PROTOCOL_ERROR", "Cannot construct download request", 8)
	}
	req.Header.Set("Authorization", "Bearer "+c.key)
	response, err := c.http.Do(req)
	if err != nil {
		return nil, Local("CLI_NETWORK_ERROR", "Cannot obtain authorized download location", 8)
	}
	if response.StatusCode != 307 {
		return c.decode(req, response, 307)
	}
	location := response.Header.Get("Location")
	response.Body.Close()
	target, err := url.Parse(location)
	if err != nil || target.Hostname() == "" || target.User != nil || target.Fragment != "" || target.Opaque != "" {
		return nil, Local("CLI_PROTOCOL_ERROR", "Invalid download location", 8)
	}
	ip := net.ParseIP(target.Hostname())
	local := target.Hostname() == "localhost" || (ip != nil && ip.IsLoopback())
	if target.Scheme != "https" && !(target.Scheme == "http" && c.base.Scheme == "http" && local) {
		return nil, Local("CLI_PROTOCOL_ERROR", "Download location requires HTTPS", 8)
	}
	// A fresh request deliberately omits Authorization, cookies and Referer.
	fetch, err := http.NewRequestWithContext(ctx, http.MethodGet, target.String(), nil)
	if err != nil {
		return nil, Local("CLI_PROTOCOL_ERROR", "Invalid download request", 8)
	}
	transfer := *c.http
	transfer.Timeout = 0
	content, err := transfer.Do(fetch)
	if err != nil {
		return nil, Local("CLI_NETWORK_ERROR", "Download transfer failed", 8)
	}
	defer content.Body.Close()
	if content.StatusCode != 200 {
		return nil, Local("CLI_DOWNLOAD_FAILED", "Object download was refused; obtain a fresh download location", 8)
	}
	if content.ContentLength >= 0 && content.ContentLength != *meta.Size {
		return nil, Local("CLI_DOWNLOAD_VERIFICATION_FAILED", "Download length differs from File metadata", 8)
	}
	random := make([]byte, 16)
	if _, err = rand.Read(random); err != nil {
		return nil, Local("CLI_FILE_ERROR", "Cannot allocate temporary filename", 8)
	}
	temp := ".matvenus-download-" + hex.EncodeToString(random)
	file, err := root.OpenFile(temp, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0600)
	if err != nil {
		return nil, Local("CLI_FILE_ERROR", "Cannot create temporary output", 8)
	}
	defer root.Remove(temp)
	defer file.Close()
	hash := sha256.New()
	count, err := io.Copy(io.MultiWriter(file, hash), io.LimitReader(content.Body, *meta.Size+1))
	if err != nil || count != *meta.Size || hex.EncodeToString(hash.Sum(nil)) != meta.SHA256 {
		return nil, Local("CLI_DOWNLOAD_VERIFICATION_FAILED", "Download is incomplete or its SHA-256 differs", 8)
	}
	if ctx.Err() != nil {
		return nil, Local("CLI_NETWORK_ERROR", "Download interrupted before installation", 8)
	}
	if err = file.Sync(); err != nil {
		return nil, Local("CLI_FILE_ERROR", "Cannot persist temporary output", 8)
	}
	if err = file.Close(); err != nil {
		return nil, Local("CLI_FILE_ERROR", "Cannot close temporary output", 8)
	}
	// Link is atomic and fails if another process created the destination meanwhile.
	if err = root.Link(temp, name); err != nil {
		return nil, Local("CLI_FILE_ERROR", "Cannot install output without overwriting; destination may exist", 8)
	}
	result, _ := json.Marshal(map[string]any{"file_id": meta.ID, "size_bytes": *meta.Size, "sha256": meta.SHA256, "downloaded": true})
	return result, nil
}

// DownloadJobOutput only follows a File declared by the account-owned Job.
func (c *Client) DownloadJobOutput(ctx context.Context, jobID, fileID, output string) (json.RawMessage, *Error) {
	raw, e := c.RequestContext(ctx, http.MethodGet, "/v1/jobs/"+jobID, nil)
	if e != nil {
		return nil, e
	}
	var job struct {
		ID    string   `json:"id"`
		Files []string `json:"output_files"`
	}
	if json.Unmarshal(raw, &job) != nil || !strings.EqualFold(job.ID, jobID) {
		return nil, Local("CLI_PROTOCOL_ERROR", "Response does not identify the requested Job", 8)
	}
	if len(job.Files) == 0 {
		return nil, Local("CLI_OUTPUT_NOT_AVAILABLE", "Job has no declared output files; inspect its status", 5)
	}
	if fileID == "" {
		if len(job.Files) != 1 {
			return nil, Local("CLI_USAGE_ERROR", "Select one declared output using --file-id", 2)
		}
		fileID = job.Files[0]
	}
	found := false
	for _, id := range job.Files {
		if strings.EqualFold(id, fileID) {
			found = true
		}
	}
	if !found {
		return nil, Local("CLI_OUTPUT_NOT_FOUND", "File is not a declared output of this Job", 5)
	}
	if !regexp.MustCompile(`^[0-9a-fA-F]{8}-[0-9a-fA-F]{4}-[0-9a-fA-F]{4}-[0-9a-fA-F]{4}-[0-9a-fA-F]{12}$`).MatchString(fileID) {
		return nil, Local("CLI_PROTOCOL_ERROR", "Invalid declared output identifier", 8)
	}
	return c.Download(ctx, fileID, output)
}
