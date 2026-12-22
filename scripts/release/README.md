# Fixed-version CLI release packages

This build command creates the five first-release binaries, Shell/PowerShell
installers, provenance, SHA-256 checksums and a detached RSA/SHA-256 signature.
It uses the exact Go version in `go.mod`, with `CGO_ENABLED=0` and `-trimpath`.
The output directory must be new; a failed build removes only its temporary stage.
No official release or publisher key is supplied by this repository.

From the repository root, with a publisher-managed RSA private PEM outside the repository:

```bash
go run ./scripts/release --version "$version" \
  --signing-key "$signing_key_path" --output "$new_release_directory"
```

The version must be explicit, for example `0.1.0-rc.1`. The key must have at least
2048 bits and owner-only read permissions on Unix. PKCS#1 and PKCS#8 RSA PEM are
accepted. Never put the private key in a release directory, repository or log.
The generated installers contain only the public key; they never obtain a trust
key from the download server. `release-public-key.pem` is a verification aid,
and its SHA-256 fingerprint appears in `release.json`.

`SHA256SUMS.sig` is a binary PKCS#1 v1.5 RSA/SHA-256 signature of the exact
`SHA256SUMS` bytes. The manifest covers binaries, both installers, provenance,
`LICENSE`, and `THIRD_PARTY_NOTICES.txt`.
Verify using a publisher public key obtained through a trusted channel:

```bash
openssl dgst -sha256 -verify "$trusted_public_key_path" \
  -signature "$new_release_directory/SHA256SUMS.sig" \
  "$new_release_directory/SHA256SUMS"
```

For platform signing, first build the binaries, sign/notarize them externally,
then package the resulting files with `--input-binaries "$signed_binaries_dir"`.
Each input must retain the corresponding fixed-version filename. Go build info
must match the CLI package, pinned toolchain, OS/architecture and CGO setting.
The host executable is version-probed. Foreign executables require the installer's
native version probe and release validation; Go omits linker flags from build
info under `-trimpath`, so build info alone cannot certify their reported version.
Prepared inputs are recorded as `external_prepared`. `packaging_git_commit` and
`source_dirty` describe the packaging checkout, and do not attest the source of
externally prepared bytes. Keep their build/signing evidence with the publication.
`native_runtime` and `platform_signing` remain `NOT_RUN` in generated provenance;
separate native/signing records must support publication approval.

## Installation

Obtain the generated installer through the trusted publisher channel first.
Review its embedded trust key against the publisher fingerprint. Local package
mode and HTTPS mode perform the same signature, digest and native version checks.
They never disable verification or fall back to an unsigned binary.

```bash
sh /path/to/trusted-release/install.sh --version "$version" \
  --release-dir /path/to/release --install-dir "$HOME/.local/bin" --update-path
# For an HTTPS publication, replace --release-dir with --base-url "$release_url".
```

Linux/macOS need POSIX shell and OpenSSL; HTTPS mode also needs curl. Neither
installer needs Go or Python, administrator rights or access to API credentials.
The default directory is `$HOME/.local/bin`. `--update-path` explicitly adds one
quoted line to `.zshrc`, `.bashrc` or `.profile`, based on `$SHELL`, without repeating
the same line. The current process can use the actual path printed on stdout.

```powershell
& C:\trusted-release\install.ps1 -Version $version `
  -ReleaseDir C:\release -InstallDir "$env:LOCALAPPDATA\MatwingsVenus\bin" -UpdatePath
# HTTPS publication: replace -ReleaseDir with -BaseUrl $releaseUrl.
```

Windows targets native amd64 PowerShell 5.1 or later. `-UpdatePath` explicitly
updates only the user's PATH, preserving existing entries. UTF-8 stdout contains
the actual installed path. Follow the publisher's native script-signing policy;
the package-manifest signature does not replace Authenticode or OS trust prompts.

Use the same installer with a chosen older/newer fixed version to roll back or
upgrade. Checks and staging precede the final same-directory executable replacement.
An existing symlink/reparse point or directory target is rejected. A failed
signature, digest, version, download or PATH write preserves the old executable.
Temporary staging is cleaned on ordinary failures. Configuration, native/file
credentials, submission keys and remote Jobs are never rewritten. PATH updates
can persist if final activation fails; abrupt process termination can leave an
owned temporary executable. Power-loss durability and platform prompts require
native release verification, and are not certified by these component tests.

## Verification

```bash
go vet ./...
go test -race -count=1 -v ./scripts/release
```

Tests use temporary signing keys and real native CLI binaries. They check all five
build targets, signatures/checksums, prepared-input validation, repeated installation,
Unicode/space/quote paths, upgrade/rollback, PATH, TLS and failed-install preservation.
Windows-only PATH tests opt in with `MATVENUS_TEST_WINDOWS_INSTALLER=1` on a
disposable runner and restore its original registry value.

## npm builds

Run `npm run build` in a clean checkout. The npm build uses the same compiler,
target list and version checks. It only writes the executables in `binaries/`.
The npm package is published using GitHub Actions trusted publishing. It does
not contain standalone installers or require the standalone signing key.

The hosted smoke tests run the archive on Linux x64 and arm64, macOS Intel
and Windows x64. Verify each preview and stable archive on Apple Silicon too.
On a native arm64 Mac, use an empty test directory and the exact archive:

```sh
prefix="$(mktemp -d)"
npm install --prefix "$prefix" --offline --no-save --ignore-scripts --no-audit --no-fund "$archive"
"$prefix/node_modules/.bin/matvenus" --version
MATVENUS_PACKAGE_ROOT="$prefix/node_modules/@matwings/matvenus-cli" EXPECTED_VERSION="$version" npm test
```
