package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/matwings/matvenus-cli/internal/credentials"
	"github.com/matwings/matvenus-cli/internal/privatefs"
	"github.com/matwings/matvenus-cli/internal/settings"
)

const (
	stubLoginID   = "browser-login-id"
	stubPollToken = "browser-private-poll-token"
	stubNewKey    = "browser-private-issued-key"
	stubOldKey    = "browser-private-old-key"
	stubEnvKey    = "browser-private-environment-key"
	stubDeadKey   = "browser-private-expired-key"
	stubDeadLogin = "previous-browser-login"
	stubCode      = "ZTMC4278"
	stubPath      = "/auth/cli/browser?ticket=test-ticket"
	stubAccountID = "abcdef00-0000-4000-8000-000000000001"
	stubNewKeyID  = "abcdef00-0000-4000-8000-000000000002"
	stubOldKeyID  = "abcdef00-0000-4000-8000-000000000003"
)

type browserScenario struct {
	url           func(*http.Request) string
	startLifetime int
	exchange      func(http.ResponseWriter, *http.Request, int)
	me            func(*accountSummary)
	complete      func(http.ResponseWriter, *http.Request, int)
	deadFirst     bool
	starts        atomic.Int32
	exchanges     atomic.Int32
	verifications atomic.Int32
	confirmations atomic.Int32
}

func (s *browserScenario) serve(t *testing.T, writer http.ResponseWriter, request *http.Request) {
	writer.Header().Set("Content-Type", "application/json")
	if request.URL.Path == "/v1/me" {
		s.verifications.Add(1)
		if request.Method != http.MethodGet {
			t.Error("Account verification was not a GET")
		}
		summary := accountSummary{ID: stubAccountID, Status: "ACTIVE", Kind: "key", KeyID: stubNewKeyID}
		switch request.Header.Get("Authorization") {
		case "Bearer " + stubNewKey:
		case "Bearer " + stubOldKey, "Bearer " + stubEnvKey:
			summary.KeyID = stubOldKeyID
		default:
			t.Error("Unexpected account verification credential")
		}
		if s.me != nil {
			s.me(&summary)
		}
		_ = json.NewEncoder(writer).Encode(summary)
		return
	}
	var body map[string]string
	if request.Method != http.MethodPost || request.Header.Get("Content-Type") != "application/json" || json.NewDecoder(request.Body).Decode(&body) != nil {
		t.Error("Expected a JSON browser login POST")
	}
	switch request.URL.Path {
	case "/auth/cli/start":
		s.starts.Add(1)
		if _, exists := request.Header["Authorization"]; exists || len(body) != 2 || len(body["installation_id"]) != 64 || body["lang"] != "zh" {
			t.Error("Unexpected start authorization or body")
		}
		link := "http://" + request.Host + stubPath
		if s.url != nil {
			link = s.url(request)
		}
		lifetime := s.startLifetime
		if lifetime == 0 {
			lifetime = 30
		}
		writer.WriteHeader(http.StatusCreated)
		fmt.Fprintf(writer, `{"login_id":%q,"login_url":%q,"poll_token":%q,"confirmation_code":%q,"expires_in":%d,"interval":1}`, stubLoginID, link, stubPollToken, stubCode, lifetime)
	case "/auth/cli/exchange":
		if len(body) != 1 || body["login_id"] != stubLoginID || request.Header.Get("Authorization") != "Bearer "+stubPollToken {
			t.Error("Exchange changed the login identity or polling credential")
		}
		attempt := int(s.exchanges.Add(1))
		if s.exchange != nil {
			s.exchange(writer, request, attempt)
		} else {
			writeIssuedLogin(writer)
		}
	case "/auth/cli/complete":
		attempt := int(s.confirmations.Add(1))
		loginID, key := stubLoginID, stubNewKey
		if attempt == 1 && s.deadFirst {
			loginID, key = stubDeadLogin, stubDeadKey
		}
		if len(body) != 1 || body["login_id"] != loginID || request.Header.Get("Authorization") != "Bearer "+key {
			t.Error("Complete used a different login identity or key")
		}
		if s.complete != nil {
			s.complete(writer, request, attempt)
		} else {
			writer.WriteHeader(http.StatusNoContent)
		}
	default:
		t.Error("Unexpected authenticated route", request.URL.Path)
		writer.WriteHeader(http.StatusNotFound)
	}
}

func writeIssuedLogin(writer http.ResponseWriter) {
	fmt.Fprintf(writer, `{"status":"issued","key":%q,"key_id":%q,"account_id":%q,"expires_at":"2027-01-01T00:00:00Z"}`, stubNewKey, stubNewKeyID, stubAccountID)
}

func writeLoginPending(writer http.ResponseWriter, retryAfter string) {
	writer.Header().Set("Retry-After", retryAfter)
	writer.WriteHeader(http.StatusAccepted)
	fmt.Fprint(writer, `{"status":"pending"}`)
}

func writeLoginError(writer http.ResponseWriter, status int, code string) {
	writer.WriteHeader(status)
	fmt.Fprintf(writer, `{"code":%q,"message":%q,"request_id":%q}`, code, "remote echo "+stubPollToken+" "+stubNewKey, "test-id")
}

type browserCLI struct {
	t          *testing.T
	dir        string
	origin     string
	input      *os.File
	opened     []string
	launchDone chan error
}

func newBrowserCLI(t *testing.T, scenario *browserScenario) *browserCLI {
	t.Helper()
	if !privatefs.Supported() {
		t.Skip("Protected credential storage unsupported")
	}
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("XDG_CONFIG_HOME", filepath.Join(home, "config"))
	t.Setenv("APPDATA", filepath.Join(home, "appdata"))
	t.Setenv("MATVENUS_API_URL", "")
	t.Setenv("MATVENUS_API_KEY", "")
	dir, e := settings.Directory()
	if e != nil {
		t.Fatal(e)
	}
	input, err := os.Open(os.DevNull)
	if err != nil {
		t.Fatal(err)
	}
	server := httptest.NewServer(http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {
		scenario.serve(t, writer, request)
	}))
	invoker := &browserCLI{t: t, dir: dir, origin: server.URL, input: input, launchDone: make(chan error, 1)}
	oldTTY, oldBrowser, oldManager := loginIsTerminal, launchLoginBrowser, credentialManager
	loginIsTerminal = func(file *os.File) bool { return file == input }
	launchLoginBrowser = func(link string) <-chan error {
		invoker.opened = append(invoker.opened, link)
		return invoker.launchDone
	}
	credentialManager = &credentials.Manager{Vault: &authVault{data: make(map[string][]byte)}}
	t.Cleanup(func() {
		server.Close()
		input.Close()
		loginIsTerminal, launchLoginBrowser, credentialManager = oldTTY, oldBrowser, oldManager
	})
	return invoker
}

func (cli *browserCLI) run(ctx context.Context, input io.Reader, args ...string) (int, string, string) {
	cli.t.Helper()
	var output, diag bytes.Buffer
	code := runInput(ctx, append([]string{"--api-url", cli.origin, "--allow-local-http"}, args...), input, &output, &diag)
	for _, secret := range []string{stubPollToken, stubNewKey, stubOldKey, stubEnvKey, stubDeadKey} {
		if strings.Contains(output.String()+diag.String(), secret) {
			cli.t.Fatal("Credential leaked in CLI output")
		}
	}
	return code, output.String(), diag.String()
}

func (cli *browserCLI) seedActive() {
	cli.t.Helper()
	if e := credentialManager.Save(context.Background(), cli.dir, cli.origin, stubOldKey, "file"); e != nil {
		cli.t.Fatal(e)
	}
}

func (cli *browserCLI) assertActive(want string) {
	cli.t.Helper()
	if key, _, e := credentialManager.Load(context.Background(), cli.dir, cli.origin); e != nil || key != want {
		cli.t.Fatal("Wrong active credential", e)
	}
}

func (cli *browserCLI) assertPending(want bool) {
	cli.t.Helper()
	if pending, e := credentialManager.LoadPending(context.Background(), cli.dir, cli.origin); e != nil || (pending != nil) != want || want && (pending.Key != stubNewKey || pending.LoginID != stubLoginID) {
		cli.t.Fatal("Wrong pending credential state", e)
	}
}

func TestInteractiveBrowserLogin(t *testing.T) {
	for _, fallback := range []bool{false, true} {
		t.Run(fmt.Sprintf("fallback=%t", fallback), func(t *testing.T) {
			ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
			defer cancel()
			openerDone := make(chan error, 1)
			scenario := &browserScenario{exchange: func(writer http.ResponseWriter, _ *http.Request, attempt int) {
				if !fallback {
					openerDone <- nil
				}
				writeIssuedLogin(writer)
			}}
			cli := newBrowserCLI(t, scenario)
			t.Setenv("MATVENUS_API_KEY", stubEnvKey)
			cli.launchDone = openerDone
			source := "system"
			args := []string{"login"}
			if fallback {
				openerDone <- errors.New(stubPollToken)
				args = append(args, "--credential-store", "file")
				source = "file"
			}
			cli.seedActive()
			code, out, diag := cli.run(ctx, cli.input, args...)
			if code != 0 || !strings.Contains(out, `"credential_source": "`+source+`"`) || !strings.Contains(out, stubNewKeyID) || !strings.Contains(diag, "Browser login complete") {
				t.Fatal(code, out, diag)
			}
			link := cli.origin + stubPath
			if len(cli.opened) != 1 || cli.opened[0] != link || !strings.Contains(diag, link) || !strings.Contains(diag, stubCode) || strings.Contains(diag, "open it manually") != fallback {
				t.Fatal("Incorrect browser or instructions", diag)
			}
			if scenario.starts.Load() != 1 || scenario.exchanges.Load() != 1 || scenario.verifications.Load() != 1 || scenario.confirmations.Load() != 1 {
				t.Fatal("Browser login skipped or duplicated an authentication step")
			}
			cli.assertActive(stubNewKey)
			cli.assertPending(false)
		})
	}
}

func TestBrowserLoginRejectsUnsafeLinksBeforeOpeningOrPrinting(t *testing.T) {
	for name, link := range map[string]func(*http.Request) string{
		"origin":   func(*http.Request) string { return "https://different.example" + stubPath },
		"scheme":   func(request *http.Request) string { return "ftp://" + request.Host + stubPath },
		"userinfo": func(request *http.Request) string { return "http://test-user@" + request.Host + stubPath },
		"fragment": func(request *http.Request) string { return "http://" + request.Host + stubPath + "#" },
		"secret": func(request *http.Request) string {
			return "http://" + request.Host + stubPath + "&secret=" + stubPollToken
		},
		"encoded secret": func(request *http.Request) string {
			return "http://" + request.Host + stubPath + "&secret=%62" + strings.TrimPrefix(stubPollToken, "b")
		},
	} {
		t.Run(name, func(t *testing.T) {
			scenario := &browserScenario{url: link}
			cli := newBrowserCLI(t, scenario)
			code, _, diag := cli.run(context.Background(), cli.input, "login")
			if code != 8 || !strings.Contains(diag, "CLI_PROTOCOL_ERROR") || strings.Contains(diag, stubCode) || strings.Contains(diag, stubPath) || len(cli.opened) != 0 || scenario.exchanges.Load() != 0 {
				t.Fatal("Unsafe link was used", code, diag)
			}
		})
	}
}

func TestBrowserLoginPollDelays(t *testing.T) {
	for _, throttled := range []bool{false, true} {
		t.Run(fmt.Sprintf("throttled=%t", throttled), func(t *testing.T) {
			ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
			defer cancel()
			timestamps := make(chan time.Time, 3)
			scenario := &browserScenario{exchange: func(writer http.ResponseWriter, _ *http.Request, attempt int) {
				select {
				case timestamps <- time.Now():
				default:
					t.Error("Unexpected extra poll")
				}
				switch attempt {
				case 1:
					if throttled {
						writer.Header().Set("Retry-After", "1")
						writeLoginError(writer, http.StatusTooManyRequests, "RATE_LIMITED")
					} else {
						writeLoginPending(writer, "0")
					}
				case 2:
					if throttled {
						writer.Header().Set("Content-Type", "text/plain")
						writer.WriteHeader(http.StatusServiceUnavailable)
						fmt.Fprint(writer, "Temporary proxy outage")
					} else {
						writeLoginPending(writer, "2")
					}
				default:
					writeIssuedLogin(writer)
				}
			}}
			cli := newBrowserCLI(t, scenario)
			if code, _, diag := cli.run(ctx, cli.input, "login", "--credential-store", "file"); code != 0 || len(timestamps) != 3 {
				t.Fatal(code, diag)
			}
			first, second, third := <-timestamps, <-timestamps, <-timestamps
			if second.Sub(first) < time.Second || third.Sub(second) < 2*time.Second || scenario.starts.Load() != 1 {
				t.Fatal("Retry did not respect interval, Retry-After or exponential backoff", second.Sub(first), third.Sub(second))
			}
		})
	}
}

func TestBrowserLoginRetriesTruncatedExchange(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	scenario := &browserScenario{exchange: func(writer http.ResponseWriter, _ *http.Request, attempt int) {
		if attempt == 1 {
			writer.Header().Set("Content-Length", "1000")
			fmt.Fprint(writer, "{")
			return
		}
		writeIssuedLogin(writer)
	}}
	cli := newBrowserCLI(t, scenario)
	if code, _, diag := cli.run(ctx, cli.input, "login", "--credential-store", "file"); code != 0 || scenario.starts.Load() != 1 || scenario.exchanges.Load() != 2 {
		t.Fatal(code, diag)
	}
}

func TestBrowserLoginStopsOnPermanentExchangeErrors(t *testing.T) {
	for _, test := range []struct {
		status, exit int
		code         string
	}{{401, 3, "UNAUTHENTICATED"}, {403, 4, "CLI_LOGIN_DENIED"}, {409, 6, "CLI_LOGIN_ALREADY_CLAIMED"}, {410, 5, "CLI_LOGIN_EXPIRED"}} {
		t.Run(test.code, func(t *testing.T) {
			scenario := &browserScenario{exchange: func(writer http.ResponseWriter, _ *http.Request, _ int) {
				writer.WriteHeader(test.status)
				fmt.Fprintf(writer, `{"code":%q,"message":%q}`, test.code, "remote echo "+stubPollToken)
			}}
			cli := newBrowserCLI(t, scenario)
			cli.seedActive()
			code, _, diag := cli.run(context.Background(), cli.input, "login", "--credential-store", "file")
			if code != test.exit || !strings.Contains(diag, test.code) || !strings.Contains(diag, "matvenus login again") ||
				strings.Contains(diag, "orphaned credential") != (test.status == 409) || scenario.exchanges.Load() != 1 || scenario.verifications.Load() != 0 || scenario.confirmations.Load() != 0 {
				t.Fatal(code, diag)
			}
			cli.assertActive(stubOldKey)
			cli.assertPending(false)
		})
	}
}

func TestBrowserLoginWaitBoundaries(t *testing.T) {
	for _, test := range []struct {
		name, errorCode string
		exit            int
	}{{"server expiry", "CLI_WAIT_TIMEOUT", 9}, {"context deadline", "CLI_WAIT_TIMEOUT", 9}, {"interrupted", "CLI_INTERRUPTED", 130}} {
		t.Run(test.name, func(t *testing.T) {
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			if test.name == "context deadline" {
				bounded, stop := context.WithTimeout(ctx, 500*time.Millisecond)
				defer stop()
				ctx = bounded
			}
			scenario := &browserScenario{startLifetime: 1, exchange: func(writer http.ResponseWriter, request *http.Request, _ int) {
				if test.name == "interrupted" {
					cancel()
					<-request.Context().Done()
					return
				}
				writeLoginPending(writer, "90")
			}}
			cli := newBrowserCLI(t, scenario)
			start := time.Now()
			code, _, diag := cli.run(ctx, cli.input, "login", "--credential-store", "file")
			if code != test.exit || !strings.Contains(diag, test.errorCode) || scenario.exchanges.Load() != 1 || time.Since(start) > 3*time.Second {
				t.Fatal(code, diag)
			}
			cli.assertPending(false)
		})
	}
}

func TestBrowserLoginChecksVerifiedIdentityBeforeStaging(t *testing.T) {
	for name, alter := range map[string]func(*accountSummary){
		"account": func(summary *accountSummary) { summary.ID = stubOldKeyID },
		"key id":  func(summary *accountSummary) { summary.KeyID = stubOldKeyID },
		"status":  func(summary *accountSummary) { summary.Status = "FROZEN" },
		"kind":    func(summary *accountSummary) { summary.Kind = "session" },
	} {
		t.Run(name, func(t *testing.T) {
			scenario := &browserScenario{me: alter}
			cli := newBrowserCLI(t, scenario)
			cli.seedActive()
			code, _, diag := cli.run(context.Background(), cli.input, "login", "--credential-store", "file")
			if code != 8 || !strings.Contains(diag, "CLI_PROTOCOL_ERROR") || scenario.verifications.Load() != 1 || scenario.confirmations.Load() != 0 {
				t.Fatal(code, diag)
			}
			cli.assertActive(stubOldKey)
			cli.assertPending(false)
		})
	}
}

func TestBrowserLoginStageFailureDoesNotCompleteOrReplaceActive(t *testing.T) {
	scenario := &browserScenario{}
	cli := newBrowserCLI(t, scenario)
	cli.seedActive()
	credentialManager.Vault = &authVault{err: errors.New(stubNewKey)}
	code, _, diag := cli.run(context.Background(), cli.input, "login")
	if code != 2 || !strings.Contains(diag, "CLI_CREDENTIAL_STORE_ERROR") || scenario.verifications.Load() != 1 || scenario.confirmations.Load() != 0 {
		t.Fatal(code, diag)
	}
	cli.assertActive(stubOldKey)
	cli.assertPending(false)
}

func TestBrowserLoginRequiresExplicitStdinForScripts(t *testing.T) {
	scenario := &browserScenario{}
	cli := newBrowserCLI(t, scenario)
	ctx := context.Background()
	if code, out, diag := cli.run(ctx, cli.input, "--json", "login"); code != 2 || !json.Valid([]byte(out)) || !strings.Contains(out, `"code":"CLI_USAGE_ERROR"`) || diag != "" {
		t.Fatal(code, out, diag)
	}
	if code, _, diag := cli.run(ctx, strings.NewReader(stubOldKey), "login"); code != 2 || !strings.Contains(diag, "--with-key-stdin") {
		t.Fatal(code, diag)
	}
	if code, out, diag := cli.run(ctx, strings.NewReader(stubOldKey), "--json", "login", "--with-key-stdin", "--credential-store", "file"); code != 0 || !strings.Contains(out, `"credential_source":"file"`) || diag != "" {
		t.Fatal(code, out, diag)
	}
	if scenario.starts.Load() != 0 || scenario.exchanges.Load() != 0 || len(cli.opened) != 0 {
		t.Fatal("Scripted login tried to launch a browser")
	}
	cli.assertActive(stubOldKey)
}

func TestBrowserLoginRecoversLostConfirmationOnNextCommand(t *testing.T) {
	for _, recoverOnLogin := range []bool{false, true} {
		t.Run(fmt.Sprintf("login=%t", recoverOnLogin), func(t *testing.T) {
			ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
			defer cancel()
			scenario := &browserScenario{complete: func(writer http.ResponseWriter, request *http.Request, attempt int) {
				switch attempt {
				case 1:
					dir, e := settings.Directory()
					if e != nil {
						t.Error(e)
						return
					}
					manager := &credentials.Manager{}
					origin := "http://" + request.Host
					if pending, e := manager.LoadPending(ctx, dir, origin); e != nil || pending == nil || pending.Key != stubNewKey {
						t.Error("Complete was sent before persisting the Key", e)
					}
					if key, _, e := manager.Load(ctx, dir, origin); e != nil || key != stubOldKey {
						t.Error("Complete was sent after premature activation", e)
					}
					conn, _, err := writer.(http.Hijacker).Hijack()
					if err != nil {
						t.Error(err)
						return
					}
					conn.Close()
				case 2:
					writeLoginError(writer, http.StatusServiceUnavailable, "SERVICE_UNAVAILABLE")
				default:
					writer.WriteHeader(http.StatusNoContent)
				}
			}}
			cli := newBrowserCLI(t, scenario)
			cli.seedActive()
			if code, _, diag := cli.run(ctx, cli.input, "login", "--credential-store", "file"); code != 8 || !strings.Contains(diag, "recover the saved login") {
				t.Fatal(code, diag)
			}
			cli.assertActive(stubOldKey)
			cli.assertPending(true)
			credentialManager = &credentials.Manager{}
			t.Setenv("MATVENUS_API_KEY", stubEnvKey)
			if code, out, diag := cli.run(ctx, cli.input, "--json", "auth", "status"); code != 0 || !strings.Contains(out, `"credential_source":"environment"`) || diag != "" || scenario.confirmations.Load() != 1 {
				t.Fatal("Environment override waited for local recovery", code, out, diag)
			}
			t.Setenv("MATVENUS_API_KEY", "")
			if recoverOnLogin {
				if code, _, diag := cli.run(ctx, cli.input, "login"); code != 7 || !strings.Contains(diag, "recover the saved login") || scenario.starts.Load() != 1 {
					t.Fatal("Uncertain recovery started a new login", code, diag)
				}
			} else {
				if code, out, diag := cli.run(ctx, cli.input, "--json", "auth", "status"); code != 0 || !json.Valid([]byte(out)) || !strings.Contains(out, stubOldKeyID) || !strings.Contains(diag, "recover the saved login") {
					t.Fatal("Uncertain recovery did not use the prior credential", code, out, diag)
				}
			}
			cli.assertActive(stubOldKey)
			cli.assertPending(true)
			args := []string{"--json", "whoami"}
			if recoverOnLogin {
				args = []string{"login"}
			}
			if code, out, diag := cli.run(ctx, cli.input, args...); code != 0 || !strings.Contains(out, stubNewKeyID) || (recoverOnLogin && !strings.Contains(diag, "Recovered the saved browser login")) {
				t.Fatal(code, out, diag)
			}
			if scenario.starts.Load() != 1 || scenario.confirmations.Load() != 3 || len(cli.opened) != 1 {
				t.Fatal("Recovery did not replay only the original confirmation")
			}
			cli.assertActive(stubNewKey)
			cli.assertPending(false)
		})
	}
}

func TestBrowserLoginClearsDefinitivelyRejectedPendingCredential(t *testing.T) {
	for _, test := range []struct {
		name         string
		remoteStatus int
		wantExit     int
		args         []string
	}{
		{"auth status requires login", 401, 3, []string{"--json", "auth", "status"}},
		{"new login continues", 403, 0, []string{"login", "--credential-store", "file"}},
	} {
		t.Run(test.name, func(t *testing.T) {
			ctx := context.Background()
			scenario := &browserScenario{deadFirst: true, complete: func(writer http.ResponseWriter, _ *http.Request, attempt int) {
				if attempt == 1 {
					writer.WriteHeader(test.remoteStatus)
					fmt.Fprintf(writer, `{"code":"AUTH_INVALID","message":%q}`, stubDeadKey)
				} else {
					writer.WriteHeader(http.StatusNoContent)
				}
			}}
			cli := newBrowserCLI(t, scenario)
			expiry := time.Date(2027, 1, 1, 0, 0, 0, 0, time.UTC)
			if _, e := credentialManager.StagePending(ctx, cli.dir, cli.origin, stubDeadKey, "system", stubDeadLogin, stubOldKeyID, expiry); e != nil {
				t.Fatal(e)
			}
			code, out, diag := cli.run(ctx, cli.input, test.args...)
			if code != test.wantExit || len(credentialManager.Vault.(*authVault).data) != 0 {
				t.Fatal("Rejected pending key not cleared", code, out, diag)
			}
			cli.assertPending(false)
			if test.wantExit != 0 {
				if !strings.Contains(out, "Run matvenus login again") || scenario.starts.Load() != 0 {
					t.Fatal("Missing re-login guidance", out)
				}
				cli.assertActive("")
			} else {
				if scenario.starts.Load() != 1 || scenario.confirmations.Load() != 2 {
					t.Fatal("Rejected pending key prevented a new login")
				}
				cli.assertActive(stubNewKey)
			}
		})
	}
}

func TestBrowserLoginStaleConfirmationCannotOverwriteExplicitCredential(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 8*time.Second)
	defer cancel()
	scenario := &browserScenario{complete: func(writer http.ResponseWriter, request *http.Request, _ int) {
		dir, e := settings.Directory()
		if e != nil {
			t.Error(e)
			return
		}
		manager := &credentials.Manager{}
		if e := manager.Save(ctx, dir, "http://"+request.Host, stubEnvKey, "file"); e != nil {
			t.Error("Concurrent explicit login was blocked by confirmation IO", e)
			return
		}
		writer.WriteHeader(http.StatusNoContent)
	}}
	cli := newBrowserCLI(t, scenario)
	cli.seedActive()
	code, _, diag := cli.run(ctx, cli.input, "login", "--credential-store", "file")
	if code != 6 || !strings.Contains(diag, "CLI_LOGIN_SUPERSEDED") {
		t.Fatal(code, diag)
	}
	cli.assertActive(stubEnvKey)
	cli.assertPending(false)
}

func TestBrowserLoginRetriesNonJSONProxy502And503(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	scenario := &browserScenario{exchange: func(writer http.ResponseWriter, _ *http.Request, attempt int) {
		switch attempt {
		case 1:
			writer.Header().Set("Content-Type", "text/plain")
			writer.WriteHeader(http.StatusBadGateway)
			_, _ = writer.Write([]byte("Bad Gateway"))
		case 2:
			writer.Header().Set("Content-Type", "text/html")
			writer.Header().Set("Retry-After", "1")
			writer.WriteHeader(http.StatusServiceUnavailable)
			_, _ = writer.Write([]byte("<html>unavailable</html>"))
		default:
			writeIssuedLogin(writer)
		}
	}}
	cli := newBrowserCLI(t, scenario)
	code, out, diag := cli.run(ctx, cli.input, "login", "--credential-store", "file")
	if code != 0 || !strings.Contains(out, stubNewKeyID) || scenario.exchanges.Load() != 3 {
		t.Fatal("Did not recover from transient non-JSON proxy errors", code, out, diag)
	}
	cli.assertActive(stubNewKey)
}
