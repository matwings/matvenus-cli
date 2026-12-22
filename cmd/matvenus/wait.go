package main

import (
	"context"
	"encoding/json"
	"net/http"
	"strings"
	"time"

	"github.com/matwings/matvenus-cli/internal/api"
)

// waitJob only observes the original Job; it never issues a write or changes identity.
func waitJob(ctx context.Context, client *api.Client, jobID string, interval time.Duration) (json.RawMessage, *api.Error, int) {
	jobID = strings.ToLower(jobID)
	interrupted := func() (json.RawMessage, *api.Error, int) {
		e := api.Local("CLI_INTERRUPTED", "Local wait interrupted; remote Job is unchanged", 130)
		if ctx.Err() == context.DeadlineExceeded {
			e = api.Local("CLI_WAIT_TIMEOUT", "Local wait timed out; remote Job still exists", 9)
		}
		e.JobID = jobID
		return nil, e, e.Exit
	}
	delay := interval
	for {
		if ctx.Err() != nil {
			return interrupted()
		}
		body, e := client.RequestContext(ctx, http.MethodGet, "/v1/jobs/"+jobID, nil)
		if ctx.Err() != nil {
			return interrupted()
		}
		sleep := interval
		if e != nil {
			if e.Exit != 7 && e.Code != "CLI_NETWORK_ERROR" {
				e.JobID = jobID
				return nil, e, e.Exit
			}
			sleep = delay
			if e.RetryAfter > sleep {
				sleep = e.RetryAfter
			}
			// Retry-After is a lower bound; the context deadline bounds even long delays.
			if delay < 30*time.Second {
				delay *= 2
				if delay > 30*time.Second {
					delay = 30 * time.Second
				}
			}
		} else {
			var job struct {
				ID     string `json:"id"`
				Status string `json:"status"`
			}
			if json.Unmarshal(body, &job) != nil || job.ID != jobID {
				e = api.Local("CLI_PROTOCOL_ERROR", "Response does not identify the requested Job", 8)
				e.JobID = jobID
				return nil, e, 8
			}
			switch job.Status {
			case "SUCCEEDED":
				return body, nil, 0
			case "FAILED", "CANCELLED", "STOPPED":
				return body, nil, 10
			case "SUBMITTING", "QUEUED", "RUNNING", "NEEDS_ATTENTION":
			default:
				e = api.Local("CLI_PROTOCOL_ERROR", "Unknown Job status", 8)
				e.JobID = jobID
				return nil, e, 8
			}
			delay = interval
		}
		timer := time.NewTimer(sleep)
		select {
		case <-ctx.Done():
			timer.Stop()
			return interrupted()
		case <-timer.C:
		}
	}
}

// waitSubmittedJob retains the locally verified submission identity in both
// terminal results and errors. The wait deadline begins after durable admission.
func waitSubmittedJob(ctx context.Context, client *api.Client, receipt json.RawMessage, interval time.Duration) (json.RawMessage, *api.Error, int) {
	var submitted struct {
		ID  string `json:"id"`
		Key string `json:"submission_key"`
	}
	if json.Unmarshal(receipt, &submitted) != nil || submitted.ID == "" || submitted.Key == "" {
		e := api.Local("CLI_PROTOCOL_ERROR", "Missing submitted Job identity", 8)
		return nil, e, e.Exit
	}
	body, e, exit := waitJob(ctx, client, submitted.ID, interval)
	if e != nil {
		e.SubmissionKey = submitted.Key
		return nil, e, exit
	}
	var result map[string]json.RawMessage
	// waitJob has already validated an object and the original Job ID.
	_ = json.Unmarshal(body, &result)
	result["submission_key"], _ = json.Marshal(submitted.Key)
	body, _ = json.Marshal(result)
	return body, nil, exit
}
