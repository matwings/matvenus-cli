package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os/exec"
	"runtime"
	"strings"
	"time"
	"unicode"

	"github.com/matwings/matvenus-cli/internal/api"
	"github.com/matwings/matvenus-cli/internal/credentials"
)

var launchLoginBrowser = openDefaultBrowser

func browserLogin(ctx context.Context, dir, origin, caFile, store string, localHTTP bool, prompt io.Writer) (json.RawMessage, *api.Error) {
	key, source, e := recoverBrowserLogin(ctx, dir, origin, caFile, localHTTP)
	if e != nil && !pendingLoginRejected(e) {
		return nil, e
	}
	if key != "" {
		summary, e := verifyKey(ctx, origin, key, caFile, localHTTP)
		if e != nil {
			e.CredentialSource = source
			return nil, e
		}
		fmt.Fprintln(prompt, "Recovered the saved browser login.")
		return authResult(source, summary), nil
	}
	client, e := api.NewUnauthenticated(origin, caFile, localHTTP)
	if e != nil {
		return nil, e
	}
	defer client.Close()
	installationID, e := credentialManager.InstallationID(ctx, dir, origin)
	if e != nil {
		return nil, e
	}
	start, e := client.StartCLILogin(ctx, installationID, "zh")
	if e != nil {
		return nil, e
	}
	if !validBrowserLink(start, origin, localHTTP) {
		return nil, api.Local("CLI_PROTOCOL_ERROR", "Browser login link or confirmation code is invalid for the configured API origin", 8)
	}
	pollCtx, cancel := context.WithTimeout(ctx, time.Duration(start.ExpiresIn)*time.Second)
	defer cancel()
	if pollCtx.Err() != nil {
		return nil, browserWaitError(pollCtx)
	}
	if _, err := fmt.Fprintf(prompt, "Open this URL in your browser: %s\nConfirmation code: %s\n", start.LoginURL, start.ConfirmationCode); err != nil {
		return nil, api.Local("CLI_TERMINAL_ERROR", "Cannot display browser login instructions", 8)
	}
	exchange, e := pollBrowserLogin(pollCtx, client, start, launchLoginBrowser(start.LoginURL), prompt)
	if e != nil {
		return nil, e
	}
	summary, e := verifyKey(ctx, origin, exchange.Key, caFile, localHTTP)
	if e != nil {
		e.RedactSecrets(start.PollToken, exchange.Key)
		return nil, e
	}
	if summary.ID != exchange.AccountID || summary.KeyID != exchange.KeyID {
		return nil, api.Local("CLI_PROTOCOL_ERROR", "Issued browser credential does not match the verified account or Key", 8)
	}
	if _, e := credentialManager.StagePending(ctx, dir, origin, exchange.Key, store, start.LoginID, exchange.KeyID, exchange.ExpiresAt); e != nil {
		e.Message += " Run matvenus login again after fixing local storage."
		return nil, e
	}
	pending := credentials.PendingCredential{LoginID: start.LoginID, KeyID: exchange.KeyID, Key: exchange.Key}
	source, e = confirmBrowserLogin(ctx, client, dir, origin, pending)
	if e != nil {
		e.RedactSecrets(start.PollToken, exchange.Key)
		return nil, e
	}
	fmt.Fprintln(prompt, "Browser login complete.")
	return authResult(source, summary), nil
}

func validBrowserLink(start api.CLILoginStart, origin string, localHTTP bool) bool {
	unescaped, err := url.PathUnescape(start.LoginURL)
	if err != nil || strings.ContainsAny(start.LoginURL, "\\#") || strings.Contains(start.LoginURL, start.PollToken) || strings.Contains(unescaped, start.PollToken) ||
		strings.Contains(start.ConfirmationCode, start.PollToken) ||
		strings.IndexFunc(start.LoginURL, unicode.IsSpace) >= 0 ||
		strings.IndexFunc(start.LoginURL+start.ConfirmationCode, func(char rune) bool {
			return unicode.IsControl(char) || unicode.Is(unicode.Cf, char)
		}) >= 0 {
		return false
	}
	link, err := url.Parse(start.LoginURL)
	if err != nil || link.User != nil || link.Opaque != "" || link.Fragment != "" {
		return false
	}
	linkOrigin, e := api.NormalizeOrigin(link.Scheme+"://"+link.Host, localHTTP)
	return e == nil && linkOrigin == origin
}

func openDefaultBrowser(link string) <-chan error {
	result := make(chan error, 1)
	go func() {
		switch runtime.GOOS {
		case "darwin":
			result <- exec.Command("open", link).Run()
		case "linux":
			result <- exec.Command("xdg-open", link).Run()
		case "windows":
			result <- exec.Command("rundll32", "url.dll,FileProtocolHandler", link).Run()
		default:
			result <- errors.New("no browser opener for this platform")
		}
	}()
	return result
}

func pollBrowserLogin(ctx context.Context, client *api.CLILoginClient, start api.CLILoginStart, launch <-chan error, prompt io.Writer) (api.CLILoginExchange, *api.Error) {
	reportLaunch := func(err error) {
		launch = nil
		if err != nil {
			fmt.Fprintln(prompt, "Could not open the browser. Copy the URL above and open it manually; the CLI will keep waiting.")
		}
	}
	observeLaunch := func() {
		select {
		case err := <-launch:
			reportLaunch(err)
		default:
		}
	}
	defer observeLaunch()
	interval := time.Duration(start.Interval) * time.Second
	backoff := interval
	for ctx.Err() == nil {
		observeLaunch()
		exchange, e := client.ExchangeCLILogin(ctx, start.LoginID, start.PollToken)
		if ctx.Err() != nil {
			break
		}
		var delay time.Duration
		if e == nil {
			if exchange.Status == "issued" {
				return exchange, nil
			}
			backoff = interval
			delay = max(interval, exchange.RetryAfter)
		} else {
			switch e.HTTPStatus {
			case http.StatusUnauthorized:
				e.Message = "The browser login transaction is no longer valid. Run matvenus login again."
				return api.CLILoginExchange{}, e
			case http.StatusForbidden:
				e.Message = "Browser login was denied. Run matvenus login again."
				return api.CLILoginExchange{}, e
			case http.StatusConflict:
				e.Message = "This browser credential was already issued. Run matvenus login again; the next successful browser login revokes any earlier orphaned credential for this account and installation."
				return api.CLILoginExchange{}, e
			case http.StatusGone:
				e.Message = "Browser login expired. Run matvenus login again."
				return api.CLILoginExchange{}, e
			case http.StatusTooManyRequests, http.StatusBadGateway, http.StatusServiceUnavailable:
			default:
				if e.Code != "CLI_NETWORK_ERROR" || (e.HTTPStatus != 0 && e.HTTPStatus != http.StatusOK && e.HTTPStatus != http.StatusAccepted) {
					return api.CLILoginExchange{}, e
				}
			}
			delay = max(backoff, e.RetryAfter)
			if backoff < 30*time.Second {
				backoff = min(2*backoff, 30*time.Second)
			}
		}
		timer := time.NewTimer(delay)
		waiting := true
		for waiting {
			select {
			case err := <-launch:
				reportLaunch(err)
			case <-ctx.Done():
				waiting = false
			case <-timer.C:
				waiting = false
			}
		}
		timer.Stop()
	}
	return api.CLILoginExchange{}, browserWaitError(ctx)
}

func browserWaitError(ctx context.Context) *api.Error {
	if ctx.Err() == context.Canceled {
		return api.Local("CLI_INTERRUPTED", "Browser login interrupted; start again with matvenus login", 130)
	}
	return api.Local("CLI_WAIT_TIMEOUT", "Browser login timed out; run matvenus login again", 9)
}

func recoverBrowserLogin(ctx context.Context, dir, origin, caFile string, localHTTP bool) (string, string, *api.Error) {
	pending, e := credentialManager.LoadPending(ctx, dir, origin)
	if e != nil || pending == nil {
		return "", "", e
	}
	client, e := api.NewUnauthenticated(origin, caFile, localHTTP)
	if e != nil {
		return "", "", e
	}
	defer client.Close()
	source, e := confirmBrowserLogin(ctx, client, dir, origin, *pending)
	if e != nil {
		return "", "", e
	}
	return pending.Key, source, nil
}

func pendingLoginRejected(e *api.Error) bool {
	return (e.HTTPStatus == http.StatusUnauthorized && e.Exit == 3) || (e.HTTPStatus == http.StatusForbidden && e.Exit == 4) ||
		(e.HTTPStatus == 0 && e.Code == "AUTH_INVALID")
}

func confirmBrowserLogin(ctx context.Context, client *api.CLILoginClient, dir, origin string, pending credentials.PendingCredential) (string, *api.Error) {
	var e *api.Error
	if pending.Key == "" {
		e = api.Local("AUTH_INVALID", "The pending credential is missing from local storage", 3)
	} else {
		e = client.CompleteCLILogin(ctx, pending.LoginID, pending.Key)
	}
	if e != nil {
		if pendingLoginRejected(e) {
			if clearError := credentialManager.ClearPending(ctx, dir, origin, pending.LoginID, pending.KeyID); clearError != nil {
				return "", clearError
			}
			e.Message = "The pending browser credential is no longer valid. Run matvenus login again."
		} else {
			e.Message = "Browser login confirmation is not known. Run matvenus login again to recover the saved login."
		}
		return "", e
	}
	activated, source, e := credentialManager.ActivatePending(ctx, dir, origin, pending.LoginID, pending.KeyID)
	if e != nil {
		e.Message += " Run matvenus login again to recover the saved login."
		return "", e
	}
	if !activated {
		return "", api.Local("CLI_LOGIN_SUPERSEDED", "Local credentials changed while confirming browser login. Check matvenus auth status or run matvenus login again.", 6)
	}
	return source, nil
}
