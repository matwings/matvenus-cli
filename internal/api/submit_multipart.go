package api

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"mime/multipart"
	"net/http"

	"github.com/matwings/matvenus-cli/internal/submissions"
)

// SubmitMultipart streams previously hashed snapshots with one bounded payload
// field. No upload bytes are buffered in memory and no automatic retry is added.
func (c *Client) SubmitMultipart(ctx context.Context, payload []byte, key string, files []submissions.Attachment) (json.RawMessage, *Error) {
	var framing bytes.Buffer
	writer := multipart.NewWriter(&framing)
	if err := writer.WriteField("payload", string(payload)); err != nil {
		return nil, Local("CLI_PROTOCOL_ERROR", "Cannot encode submission", 8)
	}
	readers := []io.Reader{}
	offset := 0
	var size int64
	for _, file := range files {
		if _, err := writer.CreateFormFile(file.Name, file.Filename); err != nil {
			return nil, Local("CLI_PROTOCOL_ERROR", "Cannot encode attachment", 8)
		}
		readers = append(readers, bytes.NewReader(append([]byte(nil), framing.Bytes()[offset:]...)), io.NewSectionReader(file.File, 0, file.Size))
		offset = framing.Len()
		if file.Size > int64(1<<63-1)-size {
			return nil, Local("CLI_FILE_ERROR", "Attachments too large", 2)
		}
		size += file.Size
	}
	if err := writer.Close(); err != nil {
		return nil, Local("CLI_PROTOCOL_ERROR", "Cannot finish submission", 8)
	}
	readers = append(readers, bytes.NewReader(framing.Bytes()[offset:]))
	if int64(framing.Len()) > int64(1<<63-1)-size {
		return nil, Local("CLI_FILE_ERROR", "Attachments too large", 2)
	}
	u := *c.base
	u.Path = "/v1/jobs"
	request, err := http.NewRequestWithContext(ctx, http.MethodPost, u.String(), io.MultiReader(readers...))
	if err != nil {
		return nil, Local("CLI_PROTOCOL_ERROR", "Cannot construct submission", 8)
	}
	request.ContentLength = size + int64(framing.Len())
	request.Header.Set("Content-Type", writer.FormDataContentType())
	request.Header.Set("Authorization", "Bearer "+c.key)
	request.Header.Set("Accept", "application/json")
	request.Header.Set("Idempotency-Key", key)
	return c.do(request, 202, c.http)
}
