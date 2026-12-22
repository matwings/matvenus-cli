"""Build and run native Linux credential tests in an isolated Secret Service."""

import argparse
import os
import shutil
import subprocess
from pathlib import Path

root = Path(__file__).resolve().parents[2]
parser = argparse.ArgumentParser(description=__doc__)
parser.add_argument("--docker-context", required=True, help="Explicit Linux Docker context")
args = parser.parse_args()
docker = ["docker", "--context", args.docker_context]
arch = subprocess.check_output(
    [*docker, "version", "--format", "{{.Server.Arch}}"], text=True
).strip()
assert arch in {"arm64", "amd64"}, "Native runner requires arm64/amd64 Linux Docker"
local = root / ".local/toolchains/go1.27.2/go/bin/go"
go = str(local) if local.is_file() else shutil.which("go")
assert go, "Go 1.27.2 is required for test compilation"
out = root / ".local/cli-secret-service-tests"
out.mkdir(parents=True, exist_ok=True)
env = {**os.environ, "GOOS": "linux", "GOARCH": arch, "CGO_ENABLED": "0", "GOTOOLCHAIN": "local"}
for name, package in [
    ("cmd", "./cmd/matvenus"),
    ("api", "./internal/api"),
    ("settings", "./internal/settings"),
    ("submissions", "./internal/submissions"),
    ("credentials", "./internal/credentials"),
    ("release", "./scripts/release"),
]:
    subprocess.run(
        [go, "test", "-c", "-o", str(out / (name + ".test")), package],
        cwd=root, env=env, check=True,
    )
subprocess.run(
    [go, "build", "-trimpath", "-o", str(out / "matvenus"), "./cmd/matvenus"],
    cwd=root, env=env, check=True,
)
release_binaries = out / "release-binaries"
release_binaries.mkdir(exist_ok=True)
for version in ["0.1.0-rc.1", "0.1.0-rc.2"]:
    subprocess.run(
        [go, "build", "-trimpath", "-buildvcs=false", "-ldflags", f"-X main.version={version}",
         "-o", str(release_binaries / f"matvenus-{version}-linux-{arch}"), "./cmd/matvenus"],
        cwd=root, env=env, check=True,
    )
shutil.copy2(Path(__file__).with_name("run.py"), out / "run.py")
image = "matvenus-cli-secret-test:local"
subprocess.run(
    [*docker, "build", "--tag", image, str(Path(__file__).parent)], check=True,
)
subprocess.run(
    [*docker, "image", "inspect", image, "--format", "{{.Id}} {{.Architecture}}"], check=True,
)
subprocess.run(
    [*docker, "run", "--rm", "--network", "none", "--cap-add", "IPC_LOCK",
     "--mount", f"type=bind,src={out},dst=/test,readonly", image],
    check=True,
)
