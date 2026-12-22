package api

import (
	"context"
	"encoding/json"
	"net/http"
	"strings"
	"time"
)

type CLILoginClient struct{ transport *Client }

func NewUnauthenticated(address, caFile string, localHTTP bool) (*CLILoginClient, *Error) {
	transport, e := newClient(address, "", caFile, localHTTP, false)
	if e != nil {
		return nil, e
	}
	return &CLILoginClient{transport: transport}, nil
}

func (c *CLILoginClient) Close() { c.transport.Close() }

type CLILoginStart struct {
	LoginID          string `json:"login_id"`
	LoginURL         string `json:"login_url"`
	PollToken        string `json:"poll_token"`
	ConfirmationCode string `json:"confirmation_code"`
	ExpiresIn        int64  `json:"expires_in"`
	Interval         int64  `json:"interval"`
}

type CLILoginExchange struct {
	Status     string        `json:"status"`
	Key        string        `json:"key"`
	KeyID      string        `json:"key_id"`
	AccountID  string        `json:"account_id"`
	ExpiresAt  time.Time     `json:"expires_at"`
	RetryAfter time.Duration `json:"-"`
}

func (c *CLILoginClient) StartCLILogin(ctx context.Context, installationID, lang string) (CLILoginStart, *Error) {
	if lang == "" {
		lang = "zh"
	}
	var start CLILoginStart
	if lang != "zh" && lang != "en" {
		return start, Local("CLI_USAGE_ERROR", "Browser login language must be zh or en", 2)
	}
	body, _, _, e := c.post(ctx, "/auth/cli/start", "", map[string]string{"installation_id": installationID, "lang": lang}, http.StatusCreated)
	if e != nil {
		e.RedactSecrets(installationID)
		return start, e
	}
	if json.Unmarshal(body, &start) != nil || strings.TrimSpace(start.LoginID) == "" || strings.TrimSpace(start.LoginURL) == "" ||
		!validLoginBearer(start.PollToken) || strings.TrimSpace(start.ConfirmationCode) == "" ||
		start.ExpiresIn <= 0 || start.ExpiresIn > maxDurationSeconds || start.Interval <= 0 || start.Interval > maxDurationSeconds {
		return CLILoginStart{}, Local("CLI_PROTOCOL_ERROR", "Invalid browser login start response", 8)
	}
	return start, nil
}

func (c *CLILoginClient) ExchangeCLILogin(ctx context.Context, loginID, pollToken string) (CLILoginExchange, *Error) {
	var exchange CLILoginExchange
	if !validLoginBearer(pollToken) {
		return exchange, Local("CLI_PROTOCOL_ERROR", "Invalid browser login polling credential", 8)
	}
	body, status, retryAfter, e := c.post(ctx, "/auth/cli/exchange", pollToken, map[string]string{"login_id": loginID}, http.StatusOK)
	if e != nil {
		return exchange, e
	}
	if status == http.StatusAccepted {
		if json.Unmarshal(body, &exchange) == nil && exchange.Status == "pending" {
			return CLILoginExchange{Status: "pending", RetryAfter: retryAfter}, nil
		}
	} else if json.Unmarshal(body, &exchange) == nil && exchange.Status == "issued" && validLoginBearer(exchange.Key) &&
		strings.TrimSpace(exchange.KeyID) != "" && strings.TrimSpace(exchange.AccountID) != "" && !exchange.ExpiresAt.IsZero() {
		if _, offset := exchange.ExpiresAt.Zone(); offset == 0 {
			exchange.ExpiresAt = exchange.ExpiresAt.UTC()
			return exchange, nil
		}
	}
	return CLILoginExchange{}, Local("CLI_PROTOCOL_ERROR", "Invalid browser login exchange response", 8)
}

func (c *CLILoginClient) CompleteCLILogin(ctx context.Context, loginID, key string) *Error {
	if !validLoginBearer(key) {
		return Local("CLI_PROTOCOL_ERROR", "Invalid browser login confirmation credential", 8)
	}
	_, _, _, e := c.post(ctx, "/auth/cli/complete", key, map[string]string{"login_id": loginID}, http.StatusNoContent)
	return e
}

func validLoginBearer(secret string) bool {
	return secret != "" && len(secret) <= 4096 && strings.IndexFunc(secret, func(char rune) bool { return char <= ' ' || char >= '\x7f' }) < 0
}

func (c *CLILoginClient) post(ctx context.Context, path, bearer string, fields map[string]string, expected int) (json.RawMessage, int, time.Duration, *Error) {
	payload, _ := json.Marshal(fields)
	req, e := c.transport.jsonRequest(ctx, http.MethodPost, path, nil, payload, bearer)
	if e != nil {
		return nil, 0, 0, e
	}
	resp, e := send(req, c.transport.http)
	if e != nil {
		return nil, 0, 0, e
	}
	status := resp.StatusCode
	if path == "/auth/cli/exchange" && status == http.StatusAccepted {
		expected = http.StatusAccepted
	}
	retryAfter := parseRetryAfter(resp.Header.Get("Retry-After"), time.Now())
	body, e := decodeResponse(req, resp, expected, true)
	if e != nil {
		e.HTTPStatus = status
		e.RetryAfter = retryAfter
	}
	return body, status, retryAfter, e
}
