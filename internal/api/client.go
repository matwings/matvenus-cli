// Package api implements the authenticated REST transport, without business rules.
package api

import (
	"bytes"
	"context"
	"crypto/tls"
	"crypto/x509"
	"encoding/json"
	"io"
	"mime"
	"net/http"
	"net/url"
	"os"
	"strconv"
	"strings"
	"time"
)

type Error struct {
	Code             string        `json:"code"`
	Message          string        `json:"message"`
	RequestID        *string       `json:"request_id"`
	Exit             int           `json:"-"`
	HTTPStatus       int           `json:"-"`
	RetryAfter       time.Duration `json:"-"`
	JobID            string        `json:"job_id,omitempty"`
	SubmissionKey    string        `json:"submission_key,omitempty"`
	CredentialSource string        `json:"credential_source,omitempty"`
}

func Local(code, message string, exit int) *Error {
	return &Error{Code: code, Message: message, Exit: exit}
}

func (e *Error) RedactSecrets(secrets ...string) {
	for _, secret := range secrets {
		if secret == "" {
			continue
		}
		e.Code = strings.ReplaceAll(e.Code, secret, "[redacted]")
		e.Message = strings.ReplaceAll(e.Message, secret, "[redacted]")
		if e.RequestID != nil {
			value := strings.ReplaceAll(*e.RequestID, secret, "[redacted]")
			e.RequestID = &value
		}
	}
}

type Client struct {
	base *url.URL
	key  string
	http *http.Client
}

func New(address, key, caFile string, localHTTP bool) (*Client, *Error) {
	return newClient(address, key, caFile, localHTTP, true)
}

func newClient(address, key, caFile string, localHTTP, requireKey bool) (*Client, *Error) {
	normalized, e := NormalizeOrigin(address, localHTTP)
	if e != nil {
		return nil, e
	}
	u, _ := url.Parse(normalized)
	if requireKey && key == "" {
		return nil, Local("AUTH_REQUIRED", "Set MATVENUS_API_KEY to an API Key", 3)
	}
	if strings.ContainsAny(key, "\r\n") {
		return nil, Local("AUTH_INVALID", "Invalid API Key", 3)
	}
	transport := http.DefaultTransport.(*http.Transport).Clone()
	if caFile != "" {
		pem, err := os.ReadFile(caFile)
		if err != nil {
			return nil, Local("CLI_CONFIG_ERROR", "Cannot read CA file", 2)
		}
		roots, err := x509.SystemCertPool()
		if err != nil {
			roots = x509.NewCertPool()
		}
		if !roots.AppendCertsFromPEM(pem) {
			return nil, Local("CLI_CONFIG_ERROR", "CA file contains no certificates", 2)
		}
		transport.TLSClientConfig = &tls.Config{RootCAs: roots, MinVersion: tls.VersionTLS12}
	}
	return &Client{base: u, key: key, http: &http.Client{Transport: transport, Timeout: 30 * time.Second, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}}, nil
}
func (c *Client) Close() { c.http.CloseIdleConnections() }

// Get performs one bounded request. Redirects and implicit retries are not followed.
func (c *Client) Get(path string, query url.Values) (json.RawMessage, *Error) {
	return c.Request(http.MethodGet, path, query)
}

// Request sends once. Cancellation remains a server-side intent, not proof of stop.
func (c *Client) Request(method, path string, query url.Values) (json.RawMessage, *Error) {
	return c.RequestContext(context.Background(), method, path, query)
}
func (c *Client) RequestContext(ctx context.Context, method, path string, query url.Values) (json.RawMessage, *Error) {
	expected := 200
	if method == http.MethodPost {
		expected = 202
	}
	if method == http.MethodDelete && strings.HasSuffix(path, "/result") {
		expected = 204
	}
	return c.request(ctx, method, path, query, nil, expected)
}
func (c *Client) CreateQuote(ctx context.Context, toolID, version string) (json.RawMessage, *Error) {
	payload := map[string]string{"tool_id": toolID}
	if version != "" {
		payload["tool_version"] = version
	}
	body, err := json.Marshal(payload)
	if err != nil {
		return nil, Local("CLI_USAGE_ERROR", "Cannot encode quote request", 2)
	}
	return c.request(ctx, http.MethodPost, "/v1/quotes", nil, body, 201)
}
func (c *Client) request(ctx context.Context, method, path string, query url.Values, payload []byte, expectedStatus int) (json.RawMessage, *Error) {
	req, e := c.jsonRequest(ctx, method, path, query, payload, c.key)
	if e != nil {
		return nil, e
	}
	return c.do(req, expectedStatus, c.http)
}
func (c *Client) jsonRequest(ctx context.Context, method, path string, query url.Values, payload []byte, bearer string) (*http.Request, *Error) {
	u := *c.base
	u.Path = path
	u.RawQuery = query.Encode()
	req, err := http.NewRequestWithContext(ctx, method, u.String(), bytes.NewReader(payload))
	if err != nil {
		return nil, Local("CLI_PROTOCOL_ERROR", "Cannot construct request", 8)
	}
	if bearer != "" {
		req.Header.Set("Authorization", "Bearer "+bearer)
	}
	req.Header.Set("Accept", "application/json")
	if payload != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	return req, nil
}
func (c *Client) do(req *http.Request, expectedStatus int, client *http.Client) (json.RawMessage, *Error) {
	resp, e := send(req, client)
	if e != nil {
		return nil, e
	}
	return c.decode(req, resp, expectedStatus)
}
func send(req *http.Request, client *http.Client) (*http.Response, *Error) {
	resp, err := client.Do(req)
	if err != nil {
		message := "Request failed: check network, TLS and API address"
		if req.Method != http.MethodGet {
			message = "Request failed; remote write outcome may be unknown. Check the existing resource before retrying."
		}
		return nil, Local("CLI_NETWORK_ERROR", message, 8)
	}
	return resp, nil
}
func (c *Client) decode(req *http.Request, resp *http.Response, expectedStatus int) (json.RawMessage, *Error) {
	return decodeResponse(req, resp, expectedStatus, false)
}
func decodeResponse(req *http.Request, resp *http.Response, expectedStatus int, incompleteIsNetworkError bool) (json.RawMessage, *Error) {
	method, path := req.Method, req.URL.Path
	defer resp.Body.Close()
	const maxBody = 4 << 20
	body, err := io.ReadAll(io.LimitReader(resp.Body, maxBody+1))
	if err != nil && incompleteIsNetworkError {
		return nil, Local("CLI_NETWORK_ERROR", "Login response was interrupted; remote outcome may be unknown", 8)
	}
	if err != nil || len(body) > maxBody {
		return nil, Local("CLI_PROTOCOL_ERROR", "Response is incomplete or exceeds 4 MiB", 8)
	}
	if expectedStatus == 204 && resp.StatusCode == 204 {
		if len(body) != 0 {
			return nil, Local("CLI_PROTOCOL_ERROR", "Unexpected no-content response body", 8)
		}
		if method == http.MethodDelete {
			return json.RawMessage(`{"deleted":true}`), nil
		}
		return nil, nil
	}
	media, _, err := mime.ParseMediaType(resp.Header.Get("Content-Type"))
	if err != nil || media != "application/json" || !json.Valid(body) {
		if incompleteIsNetworkError && (resp.StatusCode == http.StatusTooManyRequests || resp.StatusCode == http.StatusBadGateway || resp.StatusCode == http.StatusServiceUnavailable) {
			return nil, &Error{
				Code:       "CLI_TRANSIENT_UNAVAILABLE",
				Message:    "Login service temporarily unavailable",
				Exit:       7,
				HTTPStatus: resp.StatusCode,
				RetryAfter: parseRetryAfter(resp.Header.Get("Retry-After"), time.Now()),
			}
		}
		return nil, Local("CLI_PROTOCOL_ERROR", "Expected a JSON API response", 8)
	}
	if resp.StatusCode == expectedStatus {
		// Lists return arrays; metadata reads return objects. Retain raw JSON so
		// large integer values never pass through float64 conversion.
		expected := byte('{')
		if method == http.MethodGet && (path == "/v1/tools" || path == "/v1/jobs" || path == "/v1/files") {
			expected = '['
		}
		if !strings.HasSuffix(path, "/result") && strings.TrimSpace(string(body))[0] != expected {
			return nil, Local("CLI_PROTOCOL_ERROR", "Unexpected JSON response shape", 8)
		}
		return json.RawMessage(body), nil
	}
	exit := 8
	switch resp.StatusCode {
	case 401:
		exit = 3
	case 403:
		exit = 4
	case 404, 410:
		exit = 5
	case 400, 409, 413, 422:
		exit = 6
	case 429:
		exit = 7
	default:
		if resp.StatusCode >= 500 {
			exit = 7
		}
	}
	var remote Error
	if json.Unmarshal(body, &remote) != nil || remote.Code == "" || remote.Message == "" {
		return nil, Local("CLI_PROTOCOL_ERROR", "Malformed API error", 8)
	}
	remote.Exit = exit
	remote.SubmissionKey = ""
	remote.CredentialSource = ""
	remote.JobID = "" // Never accept an unsolicited job attribution from an error.
	remote.HTTPStatus = resp.StatusCode
	remote.RetryAfter = parseRetryAfter(resp.Header.Get("Retry-After"), time.Now())
	remote.RedactSecrets(strings.TrimPrefix(req.Header.Get("Authorization"), "Bearer "))
	return nil, &remote
}

const maxDurationSeconds = int64((1<<63 - 1) / time.Second)

func parseRetryAfter(value string, now time.Time) time.Duration {
	value = strings.TrimSpace(value)
	if seconds, err := strconv.ParseInt(value, 10, 64); err == nil && seconds >= 0 {
		return time.Duration(min(seconds, maxDurationSeconds)) * time.Second
	}
	if date, err := http.ParseTime(value); err == nil {
		return max(0, date.Sub(now))
	}
	return 0
}

// SubmitJSON sends one request with an already persisted stable submission key.
func (c *Client) SubmitJSON(ctx context.Context, payload []byte, key string) (json.RawMessage, *Error) {
	u := *c.base
	u.Path = "/v1/jobs"
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, u.String(), bytes.NewReader(payload))
	if err != nil {
		return nil, Local("CLI_PROTOCOL_ERROR", "Cannot construct submission", 8)
	}
	req.Header.Set("Authorization", "Bearer "+c.key)
	req.Header.Set("Accept", "application/json")
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Idempotency-Key", key)
	return c.do(req, 202, c.http)
}
