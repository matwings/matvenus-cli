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
