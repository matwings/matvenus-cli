# MatwingsVenus CLI

[![CI](https://github.com/matwings/matvenus-cli/actions/workflows/ci.yml/badge.svg)](https://github.com/matwings/matvenus-cli/actions/workflows/ci.yml)
[![npm](https://img.shields.io/npm/v/@matwings/matvenus-cli)](https://www.npmjs.com/package/@matwings/matvenus-cli)

Use `matvenus` to browse the MatwingsVenus Open Platform tool catalog, request quotes, submit jobs and retrieve results from your terminal.

## Install

With Node.js 18 or newer and npm, install the CLI globally or run it once with npx.

```sh
npm install -g @matwings/matvenus-cli
matvenus --version
matvenus --help

npx @matwings/matvenus-cli --help
```

The package includes native Go executables for macOS and Linux (x64 and arm64) and Windows (x64). Installation needs no Go toolchain or additional downloads from GitHub. To try a preview when available, install `@matwings/matvenus-cli@next`.

**Upgrading from 0.x** — Version 1 replaces the TypeScript client. The command is now `matvenus`. Configure the platform API origin and sign in again. Scripts using `matvenus-cli`, `MATVENUS_BEARER_TOKEN` or the old per-tool commands need updating.

## Connect your account

Replace the example URL with the HTTPS origin provided by your deployment. Omit paths such as `/v1`.

```sh
matvenus config set api-url https://api.example.org
matvenus config show
matvenus login
matvenus auth status
matvenus whoami
matvenus balance
```

Confirm the code shown in the terminal using the browser window opened by login. The default credential store is the system keychain, Secret Service or Windows Credential Manager. Run `matvenus logout` to sign out.

For automation, supply `MATVENUS_API_URL` and `MATVENUS_API_KEY` through your environment or secret manager. An environment key takes precedence over a stored key. Use `matvenus login --with-key-stdin` to explicitly store a key supplied via standard input. Keep secrets out of command arguments.

## Discover tools and inspect jobs

```sh
matvenus tools list
matvenus tools show TOOL_ID
matvenus tools schema TOOL_ID --tool-version VERSION
matvenus quotes create TOOL_ID --tool-version VERSION
matvenus jobs list
matvenus jobs show JOB_ID
matvenus jobs wait JOB_ID --timeout 5m
matvenus jobs result JOB_ID
matvenus jobs download JOB_ID --file-id FILE_ID --output result.dat
```

Replace uppercase placeholders with actual values. Check the tool schema and price before submitting a paid job. To submit, prepare a JSON request containing `tool_id`, `tool_version`, `quote_id` and `parameters`. Upload local inputs with `matvenus files upload PATH` and reference each ready file as required by the schema.

```sh
matvenus jobs submit --input request.json --submission-key UNIQUE_KEY
```

Use a new submission key for each distinct job. If the receipt is lost, retry with the same key and unchanged request. A wait timeout only ends local polling. Use the original job ID to resume.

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

In a clean checkout, run `npm ci`, `npm run build`, `npm test` and `npm pack`. The build creates a new `binaries/` directory. Publishing a GitHub Release with a tag such as `v1.0.0` builds the matching npm version. Mark preview tags such as `v1.0.0-rc.1` as pre-releases to publish under `next`. Stable versions use `latest`.

The [standalone installer build](https://github.com/matwings/matvenus-cli/blob/main/scripts/release/README.md) is a separate signed distribution process.

## License

The Go CLI is distributed under the MIT License. Run `matvenus license` or `matvenus notices` to read the license and third-party notices. Prior 0.x releases retain their original license.
