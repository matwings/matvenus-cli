package api

import (
	"context"
	"encoding/json"
	"encoding/pem"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestCLILoginTransport(t *testing.T) {
	server := httptest.NewTLSServer(http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {
		if request.Method != http.MethodPost || request.Header.Get("Content-Type") != "application/json" {
			t.Error("Browser login did not send a JSON POST")
		}
		var body map[string]string
		if err := json.NewDecoder(request.Body).Decode(&body); err != nil {
			t.Error(err)
		}
		writer.Header().Set("Content-Type", "application/json")
		switch request.URL.Path {
		case "/auth/cli/start":
			if _, exists := request.Header["Authorization"]; exists || len(body) != 2 || body["installation_id"] != "test-installation" || body["lang"] != "zh" {
				t.Error("Browser login start is not unauthenticated or has the wrong body")
			}
			writer.WriteHeader(http.StatusCreated)
			fmt.Fprint(writer, `{"login_id":"login-1","login_url":"https://platform.example/auth/cli/browser?ticket=abc","poll_token":"test-poll-token","confirmation_code":"ABCD1234","expires_in":600,"interval":3}`)
		case "/auth/cli/exchange":
			if request.Header.Get("Authorization") != "Bearer test-poll-token" || len(body) != 1 || body["login_id"] != "login-1" {
				t.Error("Browser login used the wrong exchange credential or identity")
			}
			writer.Header().Set("Retry-After", "12")
			writer.WriteHeader(http.StatusAccepted)
			fmt.Fprint(writer, `{"status":"pending"}`)
		case "/auth/cli/complete":
			if request.Header.Get("Authorization") != "Bearer new-test-key" || len(body) != 1 || body["login_id"] != "login-1" {
				t.Error("Browser login used the wrong completion credential or identity")
			}
			writer.WriteHeader(http.StatusNoContent)
		default:
			t.Error("Unexpected URL")
			writer.WriteHeader(http.StatusNotFound)
		}
	}))
	defer server.Close()
	ctx := context.Background()
	if client, e := NewUnauthenticated("http://localhost:9443", "", false); e == nil || client != nil {
		t.Fatal("Loopback HTTP accepted without explicit configuration")
	}
	untrusted, e := NewUnauthenticated(server.URL, "", false)
	if e != nil {
		t.Fatal(e)
	}
	defer untrusted.Close()
	if _, e = untrusted.StartCLILogin(ctx, "test-installation", ""); e == nil || e.Code != "CLI_NETWORK_ERROR" {
		t.Fatal("Untrusted TLS certificate accepted", e)
	}
	caFile := filepath.Join(t.TempDir(), "ca.pem")
	if err := os.WriteFile(caFile, pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: server.Certificate().Raw}), 0600); err != nil {
		t.Fatal(err)
	}
	client, e := NewUnauthenticated(server.URL, caFile, false)
	if e != nil {
		t.Fatal(e)
	}
	defer client.Close()
	start, e := client.StartCLILogin(ctx, "test-installation", "")
	if e != nil || start.LoginID != "login-1" || start.ConfirmationCode != "ABCD1234" || start.ExpiresIn != 600 || start.Interval != 3 {
		t.Fatal("Incorrect browser login start", e)
	}
	exchange, e := client.ExchangeCLILogin(ctx, start.LoginID, start.PollToken)
	if e != nil || exchange.Status != "pending" || exchange.RetryAfter != 12*time.Second {
		t.Fatal("Incorrect pending reply", e)
	}
	if e := client.CompleteCLILogin(ctx, start.LoginID, "new-test-key"); e != nil {
		t.Fatal(e)
	}
}

func TestCLILoginProtocolValidation(t *testing.T) {
	for _, test := range []struct {
		name, path, body string
		status           int
	}{
		{"missing login identity", "start", `{"login_url":"https://example.com","poll_token":"token","confirmation_code":"code","expires_in":600,"interval":3}`, 201},
		{"missing login URL", "start", `{"login_id":"id","poll_token":"token","confirmation_code":"code","expires_in":600,"interval":3}`, 201},
		{"missing poll token", "start", `{"login_id":"id","login_url":"https://example.com","confirmation_code":"code","expires_in":600,"interval":3}`, 201},
		{"missing confirmation code", "start", `{"login_id":"id","login_url":"https://example.com","poll_token":"token","expires_in":600,"interval":3}`, 201},
		{"zero lifetime", "start", `{"login_id":"id","login_url":"https://example.com","poll_token":"token","confirmation_code":"code","expires_in":0,"interval":3}`, 201},
		{"overflowing interval", "start", `{"login_id":"id","login_url":"https://example.com","poll_token":"token","confirmation_code":"code","expires_in":600,"interval":9223372036854775807}`, 201},
		{"wrong start status", "start", `{"login_id":"id","login_url":"https://example.com","poll_token":"token","confirmation_code":"code","expires_in":600,"interval":3}`, 200},
		{"wrong pending state", "exchange", `{"status":"issued"}`, 202},
		{"wrong issued state", "exchange", `{"status":"pending"}`, 200},
		{"missing key", "exchange", `{"status":"issued","key_id":"key-id","account_id":"account-id","expires_at":"2027-01-01T00:00:00Z"}`, 200},
		{"missing key identity", "exchange", `{"status":"issued","key":"key","account_id":"account-id","expires_at":"2027-01-01T00:00:00Z"}`, 200},
		{"missing account identity", "exchange", `{"status":"issued","key":"key","key_id":"key-id","expires_at":"2027-01-01T00:00:00Z"}`, 200},
		{"missing expiry", "exchange", `{"status":"issued","key":"key","key_id":"key-id","account_id":"account-id"}`, 200},
		{"invalid expiry", "exchange", `{"status":"issued","key":"key","key_id":"key-id","account_id":"account-id","expires_at":"tomorrow"}`, 200},
		{"non-UTC expiry", "exchange", `{"status":"issued","key":"key","key_id":"key-id","account_id":"account-id","expires_at":"2027-01-01T00:00:00+08:00"}`, 200},
		{"wrong complete status", "complete", `{"status":"completed"}`, 200},
	} {
		t.Run(test.name, func(t *testing.T) {
			server := httptest.NewServer(http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {
				writer.Header().Set("Content-Type", "application/json")
				writer.WriteHeader(test.status)
				fmt.Fprint(writer, test.body)
			}))
			defer server.Close()
			client, e := NewUnauthenticated(server.URL, "", true)
			if e != nil {
				t.Fatal(e)
			}
			defer client.Close()
			ctx := context.Background()
			switch test.path {
			case "start":
				_, e = client.StartCLILogin(ctx, "installation", "zh")
			case "exchange":
				_, e = client.ExchangeCLILogin(ctx, "login", "poll-secret")
			case "complete":
				e = client.CompleteCLILogin(ctx, "login", "key-secret")
			}
			if e == nil || e.Code != "CLI_PROTOCOL_ERROR" || e.Exit != 8 {
				t.Fatal("Unexpected success or error", e)
			}
		})
	}
}

func TestCLILoginErrorRedactionAndRedirect(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {
		if request.URL.Path == "/redirected" {
			t.Error("Browser login followed an HTTP redirect")
			return
		}
		secret := strings.TrimPrefix(request.Header.Get("Authorization"), "Bearer ")
		writer.Header().Set("Content-Type", "application/json")
		writer.Header().Set("Retry-After", time.Now().Add(30*time.Second).UTC().Format(http.TimeFormat))
		if request.URL.Path == "/auth/cli/exchange" {
			writer.WriteHeader(http.StatusTooManyRequests)
		} else {
			writer.Header().Set("Location", "/redirected")
			writer.WriteHeader(http.StatusTemporaryRedirect)
		}
		fmt.Fprintf(writer, `{"code":"remote-%s","message":%q,"request_id":%q}`, secret, "echo "+secret, secret)
	}))
	defer server.Close()
	client, e := NewUnauthenticated(server.URL, "", true)
	if e != nil {
		t.Fatal(e)
	}
	defer client.Close()
	ctx := context.Background()
	_, exchangeErr := client.ExchangeCLILogin(ctx, "id", "private-poll-token")
	completeErr := client.CompleteCLILogin(ctx, "id", "private-new-key")
	for _, item := range []struct {
		err    *Error
		secret string
		status int
	}{{exchangeErr, "private-poll-token", 429}, {completeErr, "private-new-key", 307}} {
		if item.err == nil || item.err.HTTPStatus != item.status || item.err.RetryAfter <= 0 || item.err.RetryAfter > 30*time.Second {
			t.Fatal("Did not preserve status and date-based retry hint", item.status)
		}
		body, _ := json.Marshal(item.err)
		if strings.Contains(string(body), item.secret) || item.err.Code != "remote-[redacted]" {
			t.Fatal("Bearer credential escaped redaction")
		}
	}
}
