# Native Linux Secret Service tests

From the repository root:

```bash
python tests/secret-service/check.py --docker-context colima-matvenus
```

The runner cross-compiles with the pinned Go module/toolchain, then executes on
the Docker server's native Linux architecture. It builds a test-only image with
D-Bus and GNOME Keyring and prints image/package/kernel identities. Debian package
versions are recorded at runtime; the base image is pinned by digest. Docker
context is explicit and the user's default is preserved. Build files live in
`.local/`; none of the generated binaries or keyrings enter Git.

Each container owns a new user 1000 home, session bus and password-protected login
keyring. It has only a read-only binary/runner mount and no external network.
IPC_LOCK permits the provider to lock secret memory. CLI API responses are local
fixtures. Tests send dummy Keys via stdin, validate native login/reload/refusal/
logout, then execute the CLI's Go test packages. The final test locks only this
disposable collection and verifies noninteractive failure and explicit-file cleanup.
It requires both disposable-runner opt-in flags and the expected isolated home.
Do not run the lock test against a desktop user's shared keyring.

The container is removed on exit. This verifies Linux runtime and GNOME Keyring
integration, not installers, distribution signing, KWallet, a full desktop login,
production TLS/API integration or real compute acceptance.
