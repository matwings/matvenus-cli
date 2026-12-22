package main

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"os"
	"regexp"
	"strings"

	"github.com/matwings/matvenus-cli/internal/api"
	"github.com/matwings/matvenus-cli/internal/settings"
	"github.com/matwings/matvenus-cli/internal/submissions"
)

func submitJob(ctx context.Context, client *api.Client, origin, key, caFile, inputPath, submissionKey string, localHTTP bool, stdin io.Reader, attachments map[string]string) (json.RawMessage, *api.Error) {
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
	if submissionKey == "" {
		submissionKey, err = submissions.NewKey()
		if err != nil {
			return nil, api.Local("CLI_STATE_ERROR", "Cannot generate submission key", 8)
		}
	}
	if len(submissionKey) > 255 || strings.TrimSpace(submissionKey) == "" || strings.IndexFunc(submissionKey, func(r rune) bool { return r < 33 || r > 126 }) >= 0 {
		return nil, api.Local("CLI_USAGE_ERROR", "Submission key must be 1-255 visible ASCII characters", 2)
	}
	annotate := func(e *api.Error) *api.Error { e.SubmissionKey = submissionKey; return e }
	account, e := verifyKey(ctx, origin, key, caFile, localHTTP)
	if e != nil {
		return nil, annotate(e)
	}
	dir, e := settings.Directory()
	if e != nil {
		return nil, annotate(e)
	}
	files, err := submissions.SnapshotAttachments(ctx, attachments)
	if err != nil {
		return nil, annotate(api.Local("CLI_FILE_ERROR", "Cannot snapshot attachments; no Job request sent", 8))
	}
	defer submissions.CloseAttachments(files)
	fingerprintPayload, err := submissions.FingerprintJSON(raw)
	if err != nil {
		return nil, annotate(api.Local("CLI_USAGE_ERROR", "Invalid, duplicate-field, non-UTF-8 or oversized Job JSON", 2))
	}
	intent := submissions.Intent{Version: 1, Origin: origin, AccountID: account.ID, Operation: "jobs.submit", Key: submissionKey, Fingerprint: submissions.InputFingerprint(fingerprintPayload, files)}
	prior, err := submissions.Prepare(dir, intent)
	if err != nil {
		if errors.Is(err, submissions.ErrConflict) {
			return nil, annotate(api.Local("CLI_SUBMISSION_CONFLICT", "Submission key is already bound to a different account or input", 6))
		}
		return nil, annotate(api.Local("CLI_STATE_ERROR", "Cannot persist submission identity; no Job request sent", 8))
	}
	uuid := regexp.MustCompile(`^[0-9a-fA-F]{8}-[0-9a-fA-F]{4}-[0-9a-fA-F]{4}-[0-9a-fA-F]{4}-[0-9a-fA-F]{12}$`)
	var response json.RawMessage
	if prior != "" {
		if !uuid.MatchString(prior) {
			return nil, annotate(api.Local("CLI_STATE_ERROR", "Invalid saved Job receipt", 8))
		}
		response, e = client.RequestContext(ctx, http.MethodGet, "/v1/jobs/"+prior, nil)
	} else if len(files) > 0 {
		response, e = client.SubmitMultipart(ctx, payload, submissionKey, files)
	} else {
		response, e = client.SubmitJSON(ctx, payload, submissionKey)
	}
	if e != nil {
		return nil, annotate(e)
	}
	var result map[string]json.RawMessage
	var jobID string
	if json.Unmarshal(response, &result) != nil || json.Unmarshal(result["id"], &jobID) != nil || !uuid.MatchString(jobID) || (prior != "" && jobID != prior) {
		return nil, annotate(api.Local("CLI_PROTOCOL_ERROR", "Invalid Job receipt; reuse this submission key to recover", 8))
	}
	if err = submissions.Record(dir, intent, jobID); err != nil {
		e = annotate(api.Local("CLI_STATE_ERROR", "Job accepted but receipt persistence failed; reuse this submission key", 8))
		e.JobID = jobID
		return nil, e
	}
	result["submission_key"], _ = json.Marshal(submissionKey)
	body, _ := json.Marshal(result)
	return body, nil
}
