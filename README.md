# MatwingsVenus CLI

[![CI](https://github.com/matwings/matvenus-cli/actions/workflows/ci.yml/badge.svg)](https://github.com/matwings/matvenus-cli/actions/workflows/ci.yml)
[![npm](https://img.shields.io/npm/v/@matwings/matvenus-cli)](https://www.npmjs.com/package/@matwings/matvenus-cli)

Use `matvenus` to browse the MatwingsVenus Open Platform tool catalog, check prices, submit jobs and retrieve results from your terminal.

## Set up the CLI with an AI assistant

Open this repository in an assistant that can run local commands, or attach [SKILL.md](https://github.com/matwings/matvenus-cli/blob/main/skills/matvenus/SKILL.md). Send this message:

> Use the matvenus skill to install MatVenus CLI 2.0.0, configure https://platform-test.matvenus.com, guide me through browser sign-in and list five available tools.

> 请用 matvenus Skill 在本机安装 MatVenus CLI 2.0.0，配置 https://platform-test.matvenus.com，引导我在浏览器登录，再列出 5 个可用工具。

Complete the browser confirmation yourself. Keep the confirmation code and API keys out of chat. To install the Skill from GitHub, run `npx skills add matwings/matvenus-cli --skill matvenus` and select your assistant. The npm package also contains `skills/matvenus/SKILL.md`.

## Install manually

With Node.js 18 or newer and npm, install the CLI globally or run it once with npx.

```sh
npm install -g @matwings/matvenus-cli@2.0.0
matvenus --version
matvenus --help

npx @matwings/matvenus-cli@2.0.0 --help
```

The package includes native Go executables for macOS and Linux (x64 and arm64) and Windows (x64). Installation needs no Go toolchain or additional downloads from GitHub. To try a preview when available, install `@matwings/matvenus-cli@next`.

**Upgrading from 1.x** — The platform selects the tool version. Remove `quotes create` and `--tool-version` from scripts. Omit `tool_version`, `quote_id` and `max_amount` from job JSON, including null values. The CLI no longer generates a submission key or stores local receipts. Save the job ID and supply a unique key on the first attempt if you need safe retries.

**Upgrading from 0.x** — Version 1 replaces the TypeScript client. The command is now `matvenus`. Configure the platform API origin and sign in again. Scripts using `matvenus-cli`, `MATVENUS_BEARER_TOKEN` or the old per-tool commands need updating.

## Connect your account

The following commands use the test site. For another deployment, use its HTTPS origin without a path such as `/v1`.

```sh
matvenus config set api-url https://platform-test.matvenus.com
matvenus config show
matvenus login
matvenus auth status
matvenus whoami
matvenus balance
```

Confirm the code shown in the terminal using the browser window opened by login. The default credential store is the system keychain, Secret Service or Windows Credential Manager. Run `matvenus logout` to sign out.

For automation, supply `MATVENUS_API_URL` and `MATVENUS_API_KEY` through your environment or secret manager. An environment key takes precedence over a stored key. Use `matvenus login --with-key-stdin` to explicitly store a key supplied via standard input. Keep secrets out of command arguments.

## Check prices and prepare a job

Replace `TOOL_ID` with an ID from the catalog. Read the price and execution mode from `tools show` and the input requirements from `tools schema`.

```sh
matvenus tools list
matvenus tools show TOOL_ID
matvenus tools schema TOOL_ID
```

Save a UTF-8 `request.json` with `tool_id` and `parameters`. Add `name` or `submission_profile` if needed. For a previously uploaded file, use its READY file ID in the field declared by the schema. For a local attachment, put `{"upload":"part"}` in that field and append `--file part=PATH` to the submit command.

Optionally check the JSON. Validation does not upload files, create a job or reserve funds.

```sh
matvenus --json jobs validate --input request.json
```

Read `validation_status` even when the command exits successfully. Fix `INVALID` inputs before submission. `PARTIAL` leaves file contents unchecked. The server checks the request again at submission.

## Submit and retrieve results

Submitting accepts the price in effect at that time. Time-based charges can exceed `price.initial_hold_amount`. Replace `UNIQUE_KEY` with a fresh key for this job and save the returned `id`.

```sh
matvenus jobs submit --input request.json --submission-key UNIQUE_KEY
```

The key is optional. If a response is lost, check the original job ID or use `jobs list`. Without a key, resubmission can create a second billable job. For a keyed retry, use the same account, key, input and attachments. Respect `retry_after_seconds` on `REQUEST_IN_PROGRESS` and stop on `IDEMPOTENCY_CONFLICT`.

```sh
matvenus jobs list
matvenus jobs show JOB_ID
matvenus jobs wait JOB_ID --timeout 5m
matvenus jobs result JOB_ID
matvenus jobs download JOB_ID --file-id FILE_ID --output result.dat
```

A wait timeout only ends local polling. Resume with the original job ID.

## Automation

```sh
matvenus --json tools list --limit 20
matvenus --json jobs list
matvenus --json usage --offset 0 --limit 50
```

With `--json`, stdout contains one JSON value. Check the process exit code and read `error.code`, `error.message` and `error.request_id` on failure. Follow `next_offset` when provided. See the [agent skill](https://github.com/matwings/matvenus-cli/blob/main/skills/matvenus/SKILL.md) for a complete workflow.

## Develop and release

Use the Go version pinned in [go.mod](https://github.com/matwings/matvenus-cli/blob/main/go.mod).

```sh
go vet ./...
go test ./...
go run ./cmd/matvenus --help
```

In a clean checkout, run `npm ci`, `npm run build`, `npm test` and `npm pack`. The build creates a new `binaries/` directory. Publishing a GitHub Release with a tag such as `v2.0.0` builds the matching npm version. Mark preview tags such as `v2.0.0-rc.1` as pre-releases to publish under `next`. Stable versions use `latest`.

The [standalone installer build](https://github.com/matwings/matvenus-cli/blob/main/scripts/release/README.md) is a separate signed distribution process.

## License

The Go CLI is distributed under the MIT License. Run `matvenus license` or `matvenus notices` to read the license and third-party notices. Prior 0.x releases retain their original license.
