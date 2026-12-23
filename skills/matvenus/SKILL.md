---
name: matvenus
description: Install, configure, troubleshoot and use the MatVenus CLI on macOS, Windows and Linux. Use for requests such as “帮我安装并登录 MatVenus CLI，列出 5 个工具”, checking prices, submitting requested jobs, checking status or downloading results.
---

# Matvenus

Use the CLI from the same environment as the user's files. Check exit status and parse `--json` stdout. Errors include `error.code`, a message and sometimes a request ID. If you cannot run local commands, give the user the commands for their OS and say what still needs verification.

## Install or connect

1. Check `matvenus --json --version`. For a setup request, use version 2.0.0 unless the user requests another release. For job submission or validation, require CLI 2.0.0 or later. If an older version is present, explain the required upgrade before submitting. Do not silently downgrade a newer CLI or change global settings for a read-only request.
2. If installation is requested and needed, check `node -v` and `npm -v`. Use Node.js 18 or later with npm, preferably a supported LTS from https://nodejs.org/. The package supports macOS and Linux on x64 and arm64, and Windows on x64. Run `npm install -g @matwings/matvenus-cli@2.0.0` (use npm.cmd in Windows PowerShell if scripts are blocked). No Go compiler is required. If the user lacks global write access, use a user-owned npm prefix or their Node version manager. Never elevate automatically.
3. Recheck the version in the same shell. If it is wrong, use `type -a matvenus` on macOS/Linux or `where.exe matvenus` on Windows. Compare with the npm executable under `npm prefix -g` (bin/matvenus on Unix, matvenus.cmd on Windows). Use that full path for subsequent commands if an old binary shadows it. Leave other installations intact.
4. Read `matvenus --json config show`. For a new test-site setup, run `matvenus --json config set api-url https://platform-test.matvenus.com` and verify the effective address. Honor an explicitly requested deployment. Use only the HTTPS origin, without /api or /v1. Preserve an existing site unless the user requests a switch. MATVENUS_API_URL overrides the saved address. Resolve mismatches before accessing the account. Never send an existing environment key to another site without confirming it belongs there.
5. For installation alone, report the verified version and stop. For account access, check `matvenus --json auth status`. If sign-in is needed, have the user run `matvenus login` in an interactive terminal and approve the browser prompt themselves. Keep the confirmation code, login link and credentials out of chat. After approval, recheck status. If requested, verify read-only access with `matvenus --json tools list --limit 5`. Setup and discovery never authorize uploads or compute jobs.

For CLI_NETWORK_ERROR, verify the effective HTTPS origin and TLS connection. Do not disable certificate verification. For DATABASE_UNAVAILABLE, report the server error and request ID if available. Avoid repeated login attempts or reinstalling the CLI for a backend error.

## Discover

1. Keep the verified origin and account throughout the task.
2. Run `matvenus --json tools list` (page via `--offset` while `next_offset` is non-null; last page can be empty). `matvenus --json tools schema TOOL_ID` returns only `contract` (`file_fields`, `parameter_schema`, limits, `submission_profiles`); read `price` and `execution_mode` (`production` vs `local_preview`) from `tools list` or `tools show`. Match the requested tool by ID or display name. The server selects its version.
3. For questions about available tools, schemas, or prices, use discovery and `matvenus --json tools show TOOL_ID`. For a request about an existing Job, continue from its Job ID with `jobs show`, `jobs wait`, or result retrieval as requested.

## Run

An explicit request to run a tool with an identified file authorizes sending that file to the intended platform and submitting the Job. Resolve ambiguity about the file, tool, or environment before transfer.

1. Check `price.initial_hold_amount` against the user's spending limit (hold is temporary; final charge can be higher). If a strict budget cannot be guaranteed, stop before uploading or submitting. Neither the CLI nor the server enforces a spending cap.
2. Save a JSON request (`tool_id`, `parameters`, optional `name`, plus `submission_profile` if selected or required) in a private temp file. Use a `READY` file ID as `{"file_id":"…"}`, or run `matvenus --json files upload "$input_path"` (CLI validates receipt `id`/`READY`/size/hash itself and never auto-retries). On upload failure or lost response, check `matvenus --json files list` before another upload.
3. Optionally run `matvenus --json jobs validate --input "$request_path"` (free, no Job created). Read `validation_status`: fix `errors` for `INVALID`; `PARTIAL` means file contents are unchecked.
4. The direct command is `matvenus --json jobs submit --input "$request_path"`. For agent submissions, choose a unique key before the first attempt and run `matvenus --json jobs submit --input "$request_path" --submission-key "$submission_key"` once. Save the returned `id`. To attach a local file, put `{"upload":"sequence_file"}` in the file slot (`upload` value = part name) and use `matvenus --json jobs submit --input "$request_path" --file sequence_file="$input_path" --submission-key "$submission_key"`.
5. Wait with `matvenus --json jobs wait JOB_ID --timeout 5m` (exit 0 `SUCCEEDED`; 10 with Job JSON for `FAILED`/`CANCELLED`/`STOPPED`; 9 timeout; 130 interrupt). Timeout/interrupt only end local waiting; resume on the same ID. Only `SUCCEEDED` is success; `STOPPED` with `stop_reason: local_preview` has no scientific result. Cancel via `matvenus --json jobs cancel JOB_ID` (a request, not immediate) and confirm with `matvenus --json jobs show JOB_ID`.

## Recover a lost response

- If you have a Job ID, look it up; otherwise check `matvenus --json jobs list`. Without `--submission-key` the CLI sends no `Idempotency-Key`, so resubmitting can create another billable Job. If no key was used and you cannot identify the original Job, report uncertainty and stop.
- Choose a unique key (1-255 printable ASCII, no outer spaces) **before the first submission** and retry at most once after a lost response, only with `matvenus --json jobs submit --input "$request_path" --submission-key "$submission_key"`, the same key, unchanged input (file IDs and attachments included), and the same account. On `REQUEST_IN_PROGRESS` wait `retry_after_seconds`. On `IDEMPOTENCY_CONFLICT`, stop and report.
- Remove the temporary request when you no longer need it for recovery.

## Deliver

- Once `result_available: true` (result `READY`/unexpired, settled/unlocked), get JSON via `matvenus --json jobs result JOB_ID`. If saving a local copy, write only exit-0 stdout unchanged to the requested path (or `matvenus-JOB_ID.json` there), published without overwrite (`O_EXCL`/`xb` or hard link from a private temp file in that directory; delete temp on failure).
- On `output_locked: true` (`output_lock_reason` `DEBT_UNPAID` or `null`), `403 OUTPUT_DEBT_LOCKED`, or `409 OUTPUT_SETTLEMENT_PENDING`: report status and `outstanding_amount` (`null` before settlement). Never call it empty, bypass via a new Job, or hide the lock. Debt survives expiry/deletion; repayment never restores expired/deleted outputs; CLI cannot pay. Only platform paid/corporate credits repay debt, never gift credits.
- Download declared outputs with `matvenus --json jobs download JOB_ID --file-id FILE_ID --output "$output_path"` to distinct non-existing paths. The CLI rejects IDs outside `output_files`, expired/deleted or non-`READY`/hash-mismatch files, and attempts to overwrite a local file even if the Job previously succeeded; non-zero exit means it published nothing.
- Report the Job ID, observed status, saved paths, and the server's `final_amount`, `currency` and `outstanding_amount` when settled. If the Job is pending, report its observed state and Job ID. For an unresolved submission, include the CLI error code or request ID and any submission key used.
