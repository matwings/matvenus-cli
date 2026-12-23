package main

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"os/signal"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/matwings/matvenus-cli"
	"github.com/matwings/matvenus-cli/internal/api"
	"github.com/matwings/matvenus-cli/internal/settings"
	"github.com/matwings/matvenus-cli/internal/terminal"
)

var version = "dev" // Set by the fixed-version release build.
var loginIsTerminal = terminal.IsTerminal

func run(args []string, stdout, stderr io.Writer) int {
	return runContext(context.Background(), args, stdout, stderr)
}
func runContext(ctx context.Context, args []string, stdout, stderr io.Writer) int {
	return runInput(ctx, args, os.Stdin, stdout, stderr)
}
func runInput(ctx context.Context, args []string, stdin io.Reader, stdout, stderr io.Writer) int {
	jsonOutput := false
	for _, a := range args {
		if a == "--json" {
			jsonOutput = true
		}
	}
	fail := func(e *api.Error) int {
		if jsonOutput {
			_ = json.NewEncoder(stdout).Encode(map[string]any{"error": e})
		} else {
			fmt.Fprintln(stderr, e.Code+": "+e.Message)
			if e.RetryAfterSeconds > 0 {
				fmt.Fprintf(stderr, "Retry after %d seconds with the same submission key and input.\n", e.RetryAfterSeconds)
			}
			if e.JobID != "" {
				fmt.Fprintln(stderr, "Job ID: "+e.JobID)
			}
			if e.SubmissionKey != "" {
				fmt.Fprintln(stderr, "Submission key: "+e.SubmissionKey)
			}
		}
		return e.Exit
	}
	usage := func() int { return fail(api.Local("CLI_USAGE_ERROR", "Invalid command or arguments; use --help", 2)) }
	address := os.Getenv("MATVENUS_API_URL")
	caFile := ""
	localHTTP := false
	waitTimeout := 5 * time.Minute
	timeoutSet := false
	outputPath := ""
	withKeyStdin := false
	credentialStore := ""
	inputPath := ""
	submissionKey := ""
	submitWait := false
	attachments := map[string]string{}
	var positional []string
	query := url.Values{}
	seen := map[string]bool{}
	for i := 0; i < len(args); i++ {
		a := args[i]
		if len(a) > 2 && a[:2] == "--" && a != "--help" && a != "--version" && a != "--license" && a != "--notices" {
			if seen[a] && a != "--file" {
				return usage()
			}
			seen[a] = true
			switch a {
			case "--json":
			case "--wait":
				submitWait = true
			case "--with-key-stdin":
				withKeyStdin = true
			case "--allow-local-http":
				localHTTP = true
			case "--file", "--api-url", "--ca-file", "--offset", "--limit", "--api-key-id", "--tool-id", "--created-from", "--created-before", "--status", "--timeout", "--output", "--file-id", "--credential-store", "--input", "--submission-key":
				i++
				if i >= len(args) || args[i] == "" {
					return usage()
				}
				v := args[i]
				switch a {
				case "--file":
					name, path, found := strings.Cut(v, "=")
					if !found || name == "" || name == "payload" || path == "" || len(attachments) >= 8 || strings.ContainsAny(name, "\r\n\x00") {
						return usage()
					}
					if _, exists := attachments[name]; exists {
						return usage()
					}
					attachments[name] = path
				case "--input":
					inputPath = v
				case "--submission-key":
					submissionKey = v
				case "--credential-store":
					credentialStore = v
				case "--api-url":
					address = v
				case "--ca-file":
					caFile = v
				case "--output":
					outputPath = v
				case "--timeout":
					var err error
					waitTimeout, err = time.ParseDuration(v)
					if err != nil || waitTimeout <= 0 {
						return usage()
					}
					timeoutSet = true
				default:
					names := map[string]string{"--offset": "offset", "--limit": "limit", "--api-key-id": "api_key_id", "--tool-id": "tool_id", "--created-from": "created_from", "--created-before": "created_before", "--status": "status", "--file-id": "file_id"}
					query.Set(names[a], v)
				}
			default:
				return usage()
			}
		} else {
			positional = append(positional, a)
		}
	}
	if len(positional) == 0 {
		positional = []string{"version"}
	}
	if len(positional) != 1 && positional[0] != "tools" && positional[0] != "jobs" && positional[0] != "files" && positional[0] != "config" && positional[0] != "auth" {
		return usage()
	}
	command := positional[0]
	if command != "jobs" && (inputPath != "" || submissionKey != "" || submitWait || len(attachments) > 0) {
		return usage()
	}
	if command != "login" && (withKeyStdin || credentialStore != "") {
		return usage()
	}
	if command != "usage" && command != "tools" && command != "jobs" && command != "files" && len(query) > 0 {
		return usage()
	}
	if outputPath != "" && command != "files" && command != "jobs" {
		return usage()
	}
	if timeoutSet && command != "jobs" && command != "files" {
		return usage()
	}
	if command == "login" && !withKeyStdin {
		file, ok := stdin.(*os.File)
		if jsonOutput || !ok || !loginIsTerminal(file) {
			return fail(api.Local("CLI_USAGE_ERROR", "Non-interactive or JSON login requires --with-key-stdin", 2))
		}
	}
	switch command {
	case "version", "--version":
		if jsonOutput {
			_ = json.NewEncoder(stdout).Encode(map[string]string{"name": "matvenus", "version": version})
		} else {
			fmt.Fprintf(stdout, "MatwingsVenus Open Platform CLI %s\n", version)
		}
		return 0
	case "license", "--license":
		if jsonOutput {
			_ = json.NewEncoder(stdout).Encode(map[string]string{"name": "matvenus", "version": version, "license": "MIT", "text": cli.LicenseText})
		} else {
			fmt.Fprint(stdout, cli.LicenseText)
		}
		return 0
	case "notices", "--notices":
		if jsonOutput {
			_ = json.NewEncoder(stdout).Encode(map[string]string{"name": "matvenus", "version": version, "notices": cli.ThirdPartyNoticesText})
		} else {
			fmt.Fprint(stdout, cli.ThirdPartyNoticesText)
		}
		return 0
	case "help", "--help", "-h":
		commands := []string{"version", "whoami", "balance", "usage", "tools list", "tools show", "tools schema", "jobs validate", "jobs submit", "jobs list", "jobs show", "jobs result", "jobs cancel", "jobs delete-result", "jobs wait", "jobs download", "files list", "files show", "files delete", "files upload", "files download", "config show", "config set api-url", "login", "logout", "auth status", "license", "notices"}
		if jsonOutput {
			_ = json.NewEncoder(stdout).Encode(map[string]any{"name": "matvenus", "version": version, "commands": commands})
		} else {
			fmt.Fprintln(stdout, "Usage: matvenus [--json] <version|whoami|balance|usage>\n\nAuthentication: MATVENUS_API_KEY overrides the current origin's saved Key.\nLogin: a terminal opens the browser and shows a confirmation code. Use --with-key-stdin for an existing Key; required with --json or non-interactive input.\nLogin uses system storage by default; --credential-store file is an explicit choice.\nAuth: auth status; logout clears this origin's active and pending Keys, preserving the installation ID.\nAPI origin: --api-url URL > MATVENUS_API_URL > saved config; HTTPS by default.\nConfig: config set api-url URL [--allow-local-http], config show.\nDevelopment: --allow-local-http permits loopback HTTP only.\nTLS: --ca-file PATH adds a trusted CA; standard proxy variables apply.\nUsage filters: --offset N --limit N (1-100), --api-key-id ID,\n  --tool-id ID, --created-from TIME, --created-before TIME.\nUsage totals describe the full filtered set. Tools: list [--offset N --limit N],\n  show ID, schema ID.\nLists fetch one page; tools next_offset may lead to an empty final page.\nJobs: validate --input PATH|- (JSON only, use upload placeholders for local files).\n  submit --input PATH|- [--submission-key KEY] [--wait --timeout 5m] [--file PART=PATH ...];\n  Each submission can create a billable Job. To retry safely, supply the same key and input.\n  If a response is lost without a key, check jobs list before submitting again.\n  list [--status STATUS --offset N --limit N], show/result/cancel/delete-result ID.\n  wait ID [--timeout 5m]; timeout/Ctrl+C never cancel the remote Job.\n  download ID --output PATH [--file-id FILE_UUID] [--timeout 5m].\nCancel reports the actual response, not a confirmed stop.\nFiles: list [--status STATUS --offset N --limit N], show/delete ID,\n  upload PATH [--timeout 5m], download ID --output PATH [--timeout 5m].\nTransfers verify size and SHA-256; downloads never overwrite existing files.\nLicense: license (MIT) and notices (third-party software notices).")
		}
		return 0
	}
	if command == "config" {
		if len(query) > 0 || caFile != "" || seen["--api-url"] {
			return usage()
		}
		dir, e := settings.Directory()
		if e != nil {
			return fail(e)
		}
		var value any
		switch {
		case len(positional) == 4 && positional[1] == "set" && positional[2] == "api-url":
			normalized, e := api.NormalizeOrigin(positional[3], localHTTP)
			if e != nil {
				return fail(e)
			}
			conf := settings.Config{Version: 1, APIURL: normalized, AllowLocalHTTP: localHTTP}
			if e = settings.Save(dir, conf); e != nil {
				return fail(e)
			}
			value = conf
		case len(positional) == 2 && positional[1] == "show":
			conf, e := settings.Load(dir)
			if e != nil {
				return fail(e)
			}
			source := "unset"
			effective := ""
			allow := localHTTP
			if conf != nil {
				source = "config"
				effective = conf.APIURL
				allow = allow || conf.AllowLocalHTTP
			}
			if address != "" {
				source = "environment"
				effective = address
				allow = localHTTP
			}
			if effective != "" {
				normalized, e := api.NormalizeOrigin(effective, allow)
				if e != nil {
					return fail(e)
				}
				effective = normalized
			}
			value = map[string]any{"api_url": effective, "source": source, "allow_local_http": allow}
		default:
			return usage()
		}
		enc := json.NewEncoder(stdout)
		if !jsonOutput {
			enc.SetIndent("", "  ")
		}
		if enc.Encode(value) != nil {
			return 8
		}
		return 0
	}
	if address == "" {
		dir, e := settings.Directory()
		if e != nil {
			return fail(e)
		}
		conf, e := settings.Load(dir)
		if e != nil {
			return fail(e)
		}
		if conf != nil {
			address = conf.APIURL
			localHTTP = localHTTP || conf.AllowLocalHTTP
		}
	}
	if command == "login" || command == "logout" || command == "auth" {
		action := command
		if command == "auth" {
			if len(positional) != 2 || positional[1] != "status" {
				return usage()
			}
			action = "status"
		}
		origin, e := api.NormalizeOrigin(address, localHTTP)
		if e != nil {
			return fail(e)
		}
		body, e := authCommand(ctx, action, origin, caFile, credentialStore, localHTTP, withKeyStdin, stdin, stderr)
		if ctx.Err() == context.Canceled {
			return fail(api.Local("CLI_INTERRUPTED", "Local authentication operation interrupted", 130))
		}
		if e != nil {
			return fail(e)
		}
		var out bytes.Buffer
		if jsonOutput {
			_ = json.Compact(&out, body)
		} else {
			_ = json.Indent(&out, body, "", "  ")
		}
		if _, err := fmt.Fprintln(stdout, out.String()); err != nil {
			return 8
		}
		return 0
	}
	paths := map[string]string{"whoami": "/v1/me", "balance": "/v1/balance", "usage": "/v1/usage"}
	path, ok := paths[command]
	toolAction := ""
	jobAction := ""
	method := http.MethodGet
	fileAction := ""
	if command == "files" {
		if len(positional) < 2 {
			return usage()
		}
		fileAction = positional[1]
		switch fileAction {
		case "upload":
			if len(positional) != 3 || len(query) > 0 {
				return usage()
			}
			method = http.MethodPost
		case "list":
			if len(positional) != 2 {
				return usage()
			}
			path = "/v1/files"
			for k := range query {
				if k != "offset" && k != "limit" && k != "status" {
					return usage()
				}
			}
		case "show", "delete", "download":
			if len(positional) != 3 || !regexp.MustCompile(`^[0-9a-fA-F]{8}-[0-9a-fA-F]{4}-[0-9a-fA-F]{4}-[0-9a-fA-F]{4}-[0-9a-fA-F]{12}$`).MatchString(positional[2]) || len(query) > 0 {
				return usage()
			}
			path = "/v1/files/" + positional[2]
			if fileAction == "delete" {
				method = http.MethodDelete
			}
		default:
			return usage()
		}
		ok = true
	}
	if command == "jobs" {
		if len(positional) < 2 {
			return usage()
		}
		jobAction = positional[1]
		switch jobAction {
		case "validate", "submit":
			if len(positional) != 2 || inputPath == "" || len(query) > 0 {
				return usage()
			}
			method = http.MethodPost
		case "list":
			if len(positional) != 2 {
				return usage()
			}
			path = "/v1/jobs"
			for k := range query {
				if k != "offset" && k != "limit" && k != "status" {
					return usage()
				}
			}
		case "download":
			if len(positional) != 3 || !regexp.MustCompile(`^[0-9a-fA-F]{8}-[0-9a-fA-F]{4}-[0-9a-fA-F]{4}-[0-9a-fA-F]{4}-[0-9a-fA-F]{12}$`).MatchString(positional[2]) {
				return usage()
			}
			for k := range query {
				if k != "file_id" {
					return usage()
				}
			}
			if query.Has("file_id") && !regexp.MustCompile(`^[0-9a-fA-F]{8}-[0-9a-fA-F]{4}-[0-9a-fA-F]{4}-[0-9a-fA-F]{4}-[0-9a-fA-F]{12}$`).MatchString(query.Get("file_id")) {
				return usage()
			}
		case "show", "result", "cancel", "delete-result", "wait":
			if len(positional) != 3 || !regexp.MustCompile(`^[0-9a-fA-F]{8}-[0-9a-fA-F]{4}-[0-9a-fA-F]{4}-[0-9a-fA-F]{4}-[0-9a-fA-F]{12}$`).MatchString(positional[2]) || len(query) > 0 {
				return usage()
			}
			path = "/v1/jobs/" + positional[2]
			switch jobAction {
			case "result":
				path += "/result"
			case "cancel":
				path += "/cancel"
				method = http.MethodPost
			case "delete-result":
				path += "/result"
				method = http.MethodDelete
			}
		default:
			return usage()
		}
		ok = true
	}

	if command == "tools" {
		if len(positional) < 2 {
			return usage()
		}
		toolAction = positional[1]
		switch toolAction {
		case "list":
			if len(positional) != 2 {
				return usage()
			}
			path = "/v1/tools"
			for k := range query {
				if k != "offset" && k != "limit" {
					return usage()
				}
			}
		case "show", "schema":
			if len(positional) != 3 || !regexp.MustCompile(`^[a-z][a-z0-9_-]{0,99}$`).MatchString(positional[2]) {
				return usage()
			}
			path = "/v1/tools/" + positional[2]
			if len(query) != 0 {
				return usage()
			}
		default:
			return usage()
		}
		ok = true
	}
	if jobAction != "submit" && (submissionKey != "" || submitWait || len(attachments) > 0) {
		return usage()
	}
	if inputPath != "" && jobAction != "submit" && jobAction != "validate" {
		return usage()
	}
	if (fileAction == "download" || jobAction == "download") != (outputPath != "") {
		return usage()
	}
	if timeoutSet && jobAction != "wait" && fileAction != "upload" && fileAction != "download" && jobAction != "download" && !(jobAction == "submit" && submitWait) {
		return usage()
	}
	if command == "usage" && (query.Has("status") || query.Has("file_id")) {
		return usage()
	}
	if !ok {
		return usage()
	}
	if command == "usage" || toolAction == "list" || jobAction == "list" || fileAction == "list" {
		for k, v := range map[string]string{"offset": "0", "limit": "50"} {
			if query.Get(k) == "" {
				query.Set(k, v)
			}
		}
		offset, e1 := strconv.Atoi(query.Get("offset"))
		limit, e2 := strconv.Atoi(query.Get("limit"))
		if e1 != nil || e2 != nil || offset < 0 || limit < 1 || limit > 100 {
			return usage()
		}
	}
	origin, e := api.NormalizeOrigin(address, localHTTP)
	if e != nil {
		return fail(e)
	}
	key, _, e := credentialKey(ctx, origin, caFile, localHTTP, stderr)
	if e != nil {
		return fail(e)
	}
	client, e := api.New(origin, key, caFile, localHTTP)
	if e != nil {
		return fail(e)
	}
	defer client.Close()
	var body json.RawMessage
	var submittedID string
	exitCode := 0
	if jobAction == "wait" {
		waitCtx, cancel := context.WithTimeout(ctx, waitTimeout)
		defer cancel()
		body, e, exitCode = waitJob(waitCtx, client, positional[2], 2*time.Second)
	} else {
		if jobAction == "validate" || jobAction == "submit" {
			payload, readErr := readJobInput(ctx, inputPath, stdin)
			if readErr != nil {
				return fail(readErr)
			}
			if jobAction == "validate" {
				body, e = client.ValidateJob(ctx, payload)
			} else {
				body, submittedID, e = submitJob(ctx, client, payload, submissionKey, attachments)
			}
		} else if fileAction == "upload" || fileAction == "download" || jobAction == "download" {
			transferCtx, cancel := context.WithTimeout(ctx, waitTimeout)
			if fileAction == "upload" {
				body, e = client.Upload(transferCtx, positional[2])
			} else if jobAction == "download" {
				body, e = client.DownloadJobOutput(transferCtx, positional[2], query.Get("file_id"), outputPath)
			} else {
				body, e = client.Download(transferCtx, positional[2], outputPath)
			}
			cancel()
		} else {
			body, e = client.RequestContext(ctx, method, path, query)
		}
		if ctx.Err() == context.Canceled {
			message := "Local request interrupted"
			if jobAction == "submit" {
				message += ". Check matvenus jobs list before submitting again."
			} else if method != http.MethodGet && jobAction != "validate" {
				message += ". The outcome of the remote write may be unknown."
			}
			if e == nil {
				e = api.Local("CLI_INTERRUPTED", message, 130)
				e.JobID, e.SubmissionKey = submittedID, submissionKey
			} else {
				e.Code = "CLI_INTERRUPTED"
				e.Message = message
				e.Exit = 130
			}
		}
	}
	if e != nil {
		return fail(e)
	}
	if jobAction == "submit" && submitWait {
		waitCtx, cancel := context.WithTimeout(ctx, waitTimeout)
		defer cancel()
		body, e, exitCode = waitJob(waitCtx, client, submittedID, 2*time.Second)
		if e != nil {
			e.SubmissionKey = submissionKey
			return fail(e)
		}
	}

	if jobAction == "submit" && submissionKey != "" {
		var result map[string]json.RawMessage
		_ = json.Unmarshal(body, &result)
		result["submission_key"], _ = json.Marshal(submissionKey)
		body, _ = json.Marshal(result)
	} else if toolAction == "list" || jobAction == "list" || fileAction == "list" {
		var items []json.RawMessage
		if json.Unmarshal(body, &items) != nil || items == nil {
			return fail(api.Local("CLI_PROTOCOL_ERROR", "Expected a list array", 8))
		}
		offset, _ := strconv.Atoi(query.Get("offset"))
		limit, _ := strconv.Atoi(query.Get("limit"))
		if len(items) > limit {
			return fail(api.Local("CLI_PROTOCOL_ERROR", "Page exceeds requested limit", 8))
		}
		var next *int
		if len(items) == limit {
			n := offset + len(items)
			if n < offset {
				return fail(api.Local("CLI_PROTOCOL_ERROR", "Pagination offset overflow", 8))
			}
			next = &n
		}
		body, _ = json.Marshal(map[string]any{"items": items, "offset": offset, "limit": limit, "next_offset": next})
	} else if toolAction == "schema" {
		var response map[string]json.RawMessage
		if json.Unmarshal(body, &response) != nil || len(response["contract"]) == 0 || bytes.TrimSpace(response["contract"])[0] != '{' {
			return fail(api.Local("CLI_PROTOCOL_ERROR", "Missing tool contract", 8))
		}
		body = response["contract"]
	}
	var out bytes.Buffer
	if jsonOutput {
		_ = json.Compact(&out, body)
	} else {
		_ = json.Indent(&out, body, "", "  ")
	}
	if _, err := fmt.Fprintln(stdout, out.String()); err != nil {
		return 8
	}
	return exitCode
}
func main() {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt)
	code := runContext(ctx, os.Args[1:], os.Stdout, os.Stderr)
	stop()
	os.Exit(code)
}
