package api

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"io"
	"mime/multipart"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"strings"
)

type contextReader struct {
	ctx    context.Context
	reader io.Reader
}

func (r contextReader) Read(p []byte) (int, error) {
	if err := r.ctx.Err(); err != nil {
		return 0, err
	}
	return r.reader.Read(p)
}

// Upload hashes a bounded regular file, streams multipart bytes, and checks the
// server's READY receipt. It never retries an upload with an unknown outcome.
func (c *Client) Upload(ctx context.Context, path string) (json.RawMessage, *Error) {
	if strings.ContainsAny(filepath.Base(path), "\r\n") {
		return nil, Local("CLI_FILE_ERROR", "Filename contains unsupported control characters", 2)
	}
	info, err := os.Lstat(path)
	if err != nil || !info.Mode().IsRegular() {
		return nil, Local("CLI_FILE_ERROR", "Upload requires a readable regular file (no symlink)", 2)
	}
	file, err := os.Open(path)
	if err != nil {
		return nil, Local("CLI_FILE_ERROR", "Cannot open upload file", 2)
	}
	defer file.Close()
	opened, err := file.Stat()
	if err != nil || !opened.Mode().IsRegular() || !os.SameFile(info, opened) {
		return nil, Local("CLI_FILE_ERROR", "Upload file changed during opening", 2)
	}
	size := opened.Size()
	hash := sha256.New()
	n, err := io.Copy(hash, contextReader{ctx, io.NewSectionReader(file, 0, size)})
	if err != nil || n != size {
		return nil, Local("CLI_FILE_ERROR", "Cannot hash complete upload file", 8)
	}
	digest := hex.EncodeToString(hash.Sum(nil))
	var framing bytes.Buffer
	writer := multipart.NewWriter(&framing)
	if _, err = writer.CreateFormFile("file", filepath.Base(path)); err != nil {
		return nil, Local("CLI_FILE_ERROR", "Cannot encode filename", 2)
	}
	prefixSize := framing.Len()
	if err = writer.Close(); err != nil {
		return nil, Local("CLI_FILE_ERROR", "Cannot encode multipart upload", 2)
	}
	if size > int64(1<<63-1)-int64(framing.Len()) {
		return nil, Local("CLI_FILE_ERROR", "Upload file is too large", 2)
	}
	body := io.MultiReader(bytes.NewReader(framing.Bytes()[:prefixSize]), io.NewSectionReader(file, 0, size), bytes.NewReader(framing.Bytes()[prefixSize:]))
	u := *c.base
	u.Path = "/v1/files"
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, u.String(), body)
	if err != nil {
		return nil, Local("CLI_PROTOCOL_ERROR", "Cannot construct upload request", 8)
	}
	req.ContentLength = size + int64(framing.Len())
	req.Header.Set("Content-Type", writer.FormDataContentType())
	req.Header.Set("Accept", "application/json")
	req.Header.Set("Authorization", "Bearer "+c.key)
	transfer := *c.http
	transfer.Timeout = 0 // Caller supplies a deadline covering hashing and transfer.
	response, e := c.do(req, 201, &transfer)
	if e != nil {
		return nil, e
	}
	var receipt struct {
		ID     string `json:"id"`
		Status string `json:"status"`
		Size   *int64 `json:"size_bytes"`
		SHA256 string `json:"sha256"`
	}
	if json.Unmarshal(response, &receipt) != nil || !regexp.MustCompile(`^[0-9a-fA-F]{8}-[0-9a-fA-F]{4}-[0-9a-fA-F]{4}-[0-9a-fA-F]{4}-[0-9a-fA-F]{12}$`).MatchString(receipt.ID) || receipt.Status != "READY" || receipt.Size == nil || *receipt.Size != size || receipt.SHA256 != digest {
		return nil, Local("CLI_UPLOAD_VERIFICATION_FAILED", "Upload receipt does not match the file; remote File may exist", 8)
	}
	return response, nil
}
