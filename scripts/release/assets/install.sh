#!/bin/sh
# Generated release installer: trust is pinned in this script, never downloaded.
set -eu
umask 077
version=''
base_url=''
release_dir=''
install_dir="${HOME}/.local/bin"
update_path=0
usage() { printf '%s\n' 'Usage: install.sh --version VERSION (--base-url HTTPS_URL | --release-dir PATH) [--install-dir PATH] [--update-path]' >&2; exit 2; }
while [ "$#" -gt 0 ]; do
  case "$1" in
    --version|--base-url|--release-dir|--install-dir)
      [ "$#" -ge 2 ] || usage
      case "$1" in --version) version=$2;; --base-url) base_url=$2;; --release-dir) release_dir=$2;; --install-dir) install_dir=$2;; esac
      shift 2;;
    --update-path) update_path=1; shift;;
    *) usage;;
  esac
done
[ -n "$version" ] || usage
printf '%s\n' "$version" | LC_ALL=C grep -Eq '^[0-9]+\.[0-9]+\.[0-9]+(-[0-9A-Za-z.-]+)?$' || usage
if [ -n "$base_url" ]; then [ -z "$release_dir" ] || usage; else [ -n "$release_dir" ] || usage; fi
case "$base_url" in '') ;; https://*) case "$base_url" in *'@'*|*'?'*|*'#'*) usage;; esac;; *) usage;; esac
case "$install_dir" in /*) ;; *) usage;; esac
case "$install_dir" in *':'*|*'
'*) usage;; esac
case "$(uname -s)" in Darwin) os=darwin;; Linux) os=linux;; *) printf '%s\n' 'Unsupported operating system' >&2; exit 2;; esac
case "$(uname -m)" in x86_64|amd64) arch=amd64;; arm64|aarch64) arch=arm64;; *) printf '%s\n' 'Unsupported architecture' >&2; exit 2;; esac
command -v openssl >/dev/null || { printf '%s\n' 'OpenSSL is required' >&2; exit 2; }
if [ -n "$base_url" ]; then command -v curl >/dev/null || { printf '%s\n' 'curl is required' >&2; exit 2; }; fi
work=$(mktemp -d "${TMPDIR:-/tmp}/matvenus-install.XXXXXX")
stage=''
cleanup() { [ -z "$stage" ] || rm -f "$stage"; rm -rf "$work"; }
trap cleanup EXIT
trap 'exit 130' INT
trap 'exit 143' TERM
trap 'exit 129' HUP
cat > "$work/public.pem" <<'MATVENUS_PUBLIC_KEY'
@@PUBLIC_KEY_PEM@@
MATVENUS_PUBLIC_KEY
fetch() {
  if [ -n "$release_dir" ]; then
    [ -f "$release_dir/$1" ] && [ ! -L "$release_dir/$1" ] || { printf '%s\n' 'Missing regular release artifact' >&2; exit 1; }
    cp "$release_dir/$1" "$work/$1"
  else
    curl --proto '=https' --proto-redir '=https' --tlsv1.2 --fail --silent --show-error --location --max-time 60 "${base_url%/}/$1" -o "$work/$1"
  fi
}
fetch SHA256SUMS
fetch SHA256SUMS.sig
openssl dgst -sha256 -verify "$work/public.pem" -signature "$work/SHA256SUMS.sig" "$work/SHA256SUMS" >/dev/null 2>&1 || { printf '%s\n' 'Release signature verification failed' >&2; exit 1; }
name="matvenus-${version}-${os}-${arch}"
expected=$(awk -v name="$name" '$2 == name {if (length($1)!=64 || $1 !~ /^[0-9a-f]+$/) exit 2; print $1; count++} END {if(count!=1) exit 2}' "$work/SHA256SUMS") || { printf '%s\n' 'Requested fixed version is absent or ambiguous' >&2; exit 1; }
fetch "$name"
actual=$(openssl dgst -sha256 "$work/$name" | awk '{print $NF}')
[ "$actual" = "$expected" ] || { printf '%s\n' 'Release digest mismatch' >&2; exit 1; }
chmod 755 "$work/$name"
probe() { reported=$("$1" --version) || return 1; [ "$reported" = "MatwingsVenus Open Platform CLI $version" ]; }
probe "$work/$name" || { printf '%s\n' 'Release version probe failed' >&2; exit 1; }
[ ! -L "$install_dir" ] || { printf '%s\n' 'Install directory cannot be a symlink' >&2; exit 1; }
mkdir -p "$install_dir"
[ ! -L "$install_dir/matvenus" ] || { printf '%s\n' 'Existing executable cannot be a symlink' >&2; exit 1; }
if [ -e "$install_dir/matvenus" ] && [ ! -f "$install_dir/matvenus" ]; then printf '%s\n' 'Existing executable must be a regular file' >&2; exit 1; fi
stage=$(mktemp "$install_dir/.matvenus.XXXXXX")
cp "$work/$name" "$stage"
chmod 755 "$stage"
probe "$stage" || { printf '%s\n' 'Staged version probe failed' >&2; exit 1; }
if [ "$update_path" -eq 1 ]; then
  quoted=$(printf '%s' "$install_dir" | sed "s/'/'\\\\''/g")
  line="export PATH='$quoted':\$PATH # MatwingsVenus CLI"
  profile="$HOME/.profile"
  case "${SHELL:-}" in */zsh) profile="$HOME/.zshrc";; */bash) profile="$HOME/.bashrc";; esac
  [ ! -L "$profile" ] || { printf '%s\n' 'PATH profile cannot be a symlink' >&2; exit 1; }
  if [ ! -f "$profile" ] || ! grep -Fqx "$line" "$profile"; then printf '\n%s\n' "$line" >> "$profile"; fi
fi
mv -f "$stage" "$install_dir/matvenus"
stage=''
printf '%s\n' "$install_dir/matvenus"
