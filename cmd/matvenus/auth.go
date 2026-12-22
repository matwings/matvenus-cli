package main

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"os"
	"regexp"

	"github.com/matwings/matvenus-cli/internal/api"
	"github.com/matwings/matvenus-cli/internal/credentials"
	"github.com/matwings/matvenus-cli/internal/settings"
)

var credentialManager = credentials.New()

func credentialKey(ctx context.Context, origin, caFile string, localHTTP bool, diag io.Writer) (string, string, *api.Error) {
	if key := os.Getenv("MATVENUS_API_KEY"); key != "" {
		return key, "environment", nil
	}
	dir, e := settings.Directory()
	if e != nil {
		return "", "", e
	}
	key, source, recoveryError := recoverBrowserLogin(ctx, dir, origin, caFile, localHTTP)
	if key != "" {
		return key, source, nil
	}
	if ctx.Err() == context.Canceled {
		return "", "", api.Local("CLI_INTERRUPTED", "Local authentication operation interrupted", 130)
	}
	key, source, e = credentialManager.Load(ctx, dir, origin)
	if recoveryError != nil && e == nil {
		if key == "" {
			return "", "", recoveryError
		}
		fmt.Fprintln(diag, recoveryError.Message+" Using the currently saved credential.")
	}
	return key, source, e
}

type accountSummary struct {
	ID     string `json:"id"`
	Status string `json:"status"`
	Kind   string `json:"auth_kind"`
	KeyID  string `json:"api_key_id"`
}

func verifyKey(ctx context.Context, origin, key, caFile string, localHTTP bool) (accountSummary, *api.Error) {
	var summary accountSummary
	client, e := api.New(origin, key, caFile, localHTTP)
	if e != nil {
		return summary, e
	}
	defer client.Close()
	body, e := client.RequestContext(ctx, http.MethodGet, "/v1/me", nil)
	if e != nil {
		return summary, e
	}
	uuid := regexp.MustCompile(`^[0-9a-fA-F]{8}-[0-9a-fA-F]{4}-[0-9a-fA-F]{4}-[0-9a-fA-F]{4}-[0-9a-fA-F]{12}$`)
	if json.Unmarshal(body, &summary) != nil || !uuid.MatchString(summary.ID) || !uuid.MatchString(summary.KeyID) || summary.Kind != "key" || summary.Status != "ACTIVE" {
		return summary, api.Local("CLI_PROTOCOL_ERROR", "Invalid authenticated Account response", 8)
	}
	return summary, nil
}
func authCommand(ctx context.Context, action, origin, caFile, store string, localHTTP, withStdin bool, stdin io.Reader, prompt io.Writer) (json.RawMessage, *api.Error) {
	dir, e := settings.Directory()
	if e != nil {
		return nil, e
	}
	if action == "logout" {
		if e = credentialManager.Delete(ctx, dir, origin); e != nil {
			return nil, e
		}
		source := "none"
		active := os.Getenv("MATVENUS_API_KEY") != ""
		if active {
			source = "environment"
		}
		body, _ := json.Marshal(map[string]any{"logged_out": true, "credential_source": source, "environment_override_active": active})
		return body, nil
	}
	source := "stdin"
	key := ""
	if action == "login" {
		if store == "" {
			store = "system"
		}
		if store != "system" && store != "file" {
			return nil, api.Local("CLI_USAGE_ERROR", "Credential store must be system or file", 2)
		}
		if !withStdin {
			return browserLogin(ctx, dir, origin, caFile, store, localHTTP, prompt)
		}
		key, e = readLoginKey(ctx, stdin)
		if e != nil {
			return nil, e
		}
	} else {
		key, source, e = credentialKey(ctx, origin, caFile, localHTTP, prompt)
		if e != nil {
			return nil, e
		}
	}
	summary, e := verifyKey(ctx, origin, key, caFile, localHTTP)
	if e != nil {
		e.CredentialSource = source
		return nil, e
	}
	if action == "login" {
		if e = credentialManager.Save(ctx, dir, origin, key, store); e != nil {
			return nil, e
		}
		source = store
	}
	return authResult(source, summary), nil
}

func authResult(source string, summary accountSummary) json.RawMessage {
	body, _ := json.Marshal(map[string]any{"credential_source": source, "account": summary})
	return body
}
