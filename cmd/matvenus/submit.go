package main

import (
	"context"
	"encoding/json"
	"io"
	"os"
	"regexp"
	"strings"

	"github.com/matwings/matvenus-cli/internal/api"
	"github.com/matwings/matvenus-cli/internal/submissions"
)

func readJobInput(ctx context.Context, inputPath string, stdin io.Reader) ([]byte, *api.Error) {
	input := stdin
	if inputPath != "-" {
		info, err := os.Lstat(inputPath)
		if err != nil || !info.Mode().IsRegular() {
			return nil, api.Local("CLI_FILE_ERROR", "Submission input must be a regular JSON file or - for stdin", 2)
		}
		file, err := os.Open(inputPath)
		if err != nil {
			return nil, api.Local("CLI_FILE_ERROR", "Cannot open submission input", 2)
		}
		defer file.Close()
		input = file
	}
	type readResult struct {
		data []byte
		err  error
	}
	ready := make(chan readResult, 1)
	go func() { data, err := io.ReadAll(io.LimitReader(input, 131073)); ready <- readResult{data, err} }()
	var raw []byte
	select {
	case <-ctx.Done():
		return nil, api.Local("CLI_INTERRUPTED", "Submission input interrupted before request", 130)
	case read := <-ready:
		if read.err != nil {
			return nil, api.Local("CLI_FILE_ERROR", "Cannot read submission input", 2)
		}
		raw = read.data
	}
	payload, err := submissions.CanonicalJSON(raw)
	if err != nil {
		return nil, api.Local("CLI_USAGE_ERROR", "Invalid, duplicate-field, non-UTF-8 or oversized Job JSON", 2)
	}
	return payload, nil
}

func submitJob(ctx context.Context, client *api.Client, payload []byte, submissionKey string, attachments map[string]string) (json.RawMessage, string, *api.Error) {
	if len(submissionKey) > 255 || strings.TrimSpace(submissionKey) != submissionKey ||
		strings.IndexFunc(submissionKey, func(r rune) bool { return r < 32 || r > 126 }) >= 0 {
		return nil, "", api.Local("CLI_USAGE_ERROR", "Use 1-255 printable ASCII characters without leading or trailing spaces", 2)
	}
	files, err := submissions.SnapshotAttachments(ctx, attachments)
	if err != nil {
		return nil, "", api.Local("CLI_FILE_ERROR", "Cannot snapshot attachments. No Job request sent.", 8)
	}
	defer submissions.CloseAttachments(files)
	var response json.RawMessage
	var e *api.Error
	if len(files) > 0 {
		response, e = client.SubmitMultipart(ctx, payload, submissionKey, files)
	} else {
		response, e = client.SubmitJSON(ctx, payload, submissionKey)
	}
	var job struct {
		ID string `json:"id"`
	}
	if e == nil {
		if json.Unmarshal(response, &job) != nil || !regexp.MustCompile(`^[0-9a-fA-F]{8}-[0-9a-fA-F]{4}-[0-9a-fA-F]{4}-[0-9a-fA-F]{4}-[0-9a-fA-F]{12}$`).MatchString(job.ID) {
			e = api.Local("CLI_PROTOCOL_ERROR", "Invalid Job receipt.", 8)
		}
	}
	if e != nil {
		e.SubmissionKey = submissionKey
		if e.Code == "CLI_NETWORK_ERROR" {
			e.Message = "Could not confirm submission. Check matvenus jobs list before submitting again."
		} else if e.Exit == 8 || e.HTTPStatus >= 500 {
			e.Message += " Check matvenus jobs list before submitting again."
		}
		return nil, "", e
	}
	return response, job.ID, nil
}
