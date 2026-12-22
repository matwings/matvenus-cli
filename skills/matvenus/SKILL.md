---
name: matvenus
description: Use the MatwingsVenus Open Platform CLI to discover tools, check prices, run a local FASTA through platform protein-property prediction, or resume a platform job and save its results. Use when the user asks to run or inspect a Matvenus task, including requests like “用这个 FASTA 跑一次蛋白性质预测，把结果存到当前目录”.
---

# Matvenus

Use the installed `matvenus` executable with `--json`. Check the command's exit status and parse its stdout as JSON. Errors have an `error` object with a code, a message, and a request ID when available.

## Discover

1. Run `matvenus --json config show` to identify the effective API origin and `matvenus --json auth status` to verify the configured credential. Honor the user's requested environment and keep the same origin through the workflow. If login is needed, direct the user to `matvenus login` in their terminal. Keep API keys in the existing credential store or configured environment.
2. Run `matvenus --json tools list` and follow `next_offset` if needed to locate the intended tool. Read `matvenus --json tools schema TOOL_ID --tool-version VERSION` for the exact enabled release. Use its input schema, file fields, defaults, limits, and submission profiles. For protein-property prediction, discover the live release by its ID or display name. Check the catalog's `execution_mode` to distinguish a requested local preview from scientific execution.
3. For questions about available tools, schemas, or prices, use discovery and `matvenus --json tools show TOOL_ID --tool-version VERSION`. For a request about an existing Job, continue from its Job ID with `jobs show`, `jobs wait`, or result retrieval as requested.

## Run

An explicit request to run a tool with an identified file authorizes sending that file to the intended platform and submitting the Job. Resolve ambiguity about the file, tool, or environment before transfer.

1. Obtain a quote with `matvenus --json quotes create TOOL_ID --tool-version VERSION`. Use the returned pricing, `price.initial_hold_amount`, `effective_max_amount` and `billing_policy`/`limit_migration_status` to check any constraints in the user's request. `effective_max_amount: null` means the standard ordinary policy has no fixed per-job cap; do not invent a 500 limit. If the quote cannot satisfy a stated spending limit, pause before uploading. For time-based pricing, distinguish the rate, the initial hold and the final charge. New ordinary quotes are `STANDARD_V2`; historical custom-limit accounts (including `PENDING`) are not blocked by old amounts, migration state or consent. For time-based pricing the quote reports the configured reserve policy and the effective execution hard limit.
2. Use the schema to build the parameters. For each local input, call `matvenus --json files upload "$input_path"`, confirm its receipt is `READY`, and put its `id` into a `{"file_id":"…"}` value under the declared field. Reuse a user-supplied READY file ID when provided. If an upload's outcome is uncertain, check the original attempt before repeating it.
3. Build the Job JSON with `tool_id`, `tool_version`, `quote_id` from the quote's `id`, and `parameters`. Include `submission_profile` when the user selects a declared profile or the schema requires one. Do not add `max_amount` for a standard ordinary job; an explicit non-empty value is rejected with `409 EXPLICIT_LIMIT_UNSUPPORTED`. If the server returns `409 QUOTE_MISMATCH` or a `BILLING_*` policy error, report it and ask the user to refresh or re-confirm; do not edit the amount or automatically resubmit. Save the request in a private temporary file and record one unique submission key for this logical Job before calling `matvenus --json jobs submit --input "$request_path" --submission-key "$submission_key"`. Keep both available across shell calls until a Job ID is known.
   - **Job ID received, even after a timeout.** Query that Job ID. Remove the temporary request file when recovery no longer needs it.
   - **No ID and uncertain outcome** (`CLI_NETWORK_ERROR`, lost receipt, interruption after sending). Replay once with the same key and unchanged request file. Keep the original quote and file IDs. If still uncertain, report the original key.
   - **Definitive rejection.** Report the error. Do not treat it as a lost receipt.
4. Use `matvenus --json jobs wait JOB_ID --timeout 5m` to wait for a terminal status. The receipt means the Job was accepted. A timeout or interruption ends only the local wait. Resume with the same Job ID. A `STOPPED` Job with `stop_reason: local_preview` has no scientific result. A scientific result requires `SUCCEEDED`. For a failed, stopped, or cancelled Job, report its state, relevant error or stop reason, and actual charge if available.

## Deliver

- When the successful Job reports `result_available: true`, get the original JSON with `matvenus --json jobs result JOB_ID`. If the user asked for a local copy, save the successful stdout unchanged to the requested path or to `matvenus-JOB_ID.json` in the requested directory. Capture it in a private temporary file in the destination directory and publish it without overwriting an existing file. Discard the temporary file on failure.
- If the Job reports `output_locked: true` / `output_lock_reason: DEBT_UNPAID`, or a result/output request returns `403 OUTPUT_DEBT_LOCKED` or `409 OUTPUT_SETTLEMENT_PENDING`, report the unpaid debt/status (`outstanding_amount`) to the user; do not treat it as an empty result, retry as a new Job, or hide the lock. Debt remains after expiry or deletion and must be settled through platform credits, not the CLI.
- Download any requested declared output file with `matvenus --json jobs download JOB_ID --file-id FILE_ID --output "$output_path"` using a File ID from that Job's `output_files`. Choose a distinct local path for each output. Treat expiry or deletion as an error even if the Job previously succeeded.
- Report the Job ID, observed status, saved paths, and the server's `final_amount`, `currency` and `outstanding_amount` when settled. If the Job is pending, report its observed state and Job ID. For an unresolved submission without a Job ID, report the original submission key and the CLI error code or request ID.
