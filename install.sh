#!/bin/sh
# Installs lipstick from a published release, as a systemd service.
#
#   sh install.sh server --config FILE [--version TAG] [--root DIR]
#   sh install.sh client --config FILE [--ca FILE] [--version TAG] [--root DIR]
#
# What it does:
#   1. Picks the release (--version, or the latest one) and the binary for this machine
#      (linux amd64 or arm64).
#   2. Downloads that binary and SHA256SUMS from the release, and refuses to continue if
#      the checksum does not match.
#   3. Downloads the source of the same tag, for the service unit and the installer of
#      the role, and runs that role's install.sh with the verified binary. That installer
#      checks the configuration before it touches the system.
#
# Options:
#   --config FILE   the configuration to install. Required. Copy config.yml.example from
#                   server/ or client/ and fill in the values. Nothing is generated for you.
#   --ca FILE       client only: PEM file of the server certificate or its CA.
#   --version TAG   release to install, for example v0.1.0. Default: the latest release.
#   --root DIR      install under DIR instead of /, with no user, service or start. For
#                   staging and tests.
#   --base-url URL  where releases are downloaded from. Default: https://github.com/onnasoft/lipstick.
#                   With a different base URL, --version is required.
#
# Needs: curl, sha256sum, tar, and (unless --root) root, systemd and useradd.
# Requires PostgreSQL and NATS for the server: they are not installed here.
set -eu

repo=onnasoft/lipstick
base_url=https://github.com/$repo
role=""
config_src=""
ca_src=""
version=""
root=""
base_given=0

# usage prints the comment block at the top of this file.
usage() {
  awk 'NR == 1 { next } /^#/ { sub(/^# ?/, ""); print; next } { exit }' "$0"
}

die() {
  echo "install.sh: $*" >&2
  exit 1
}

# abspath FILE prints an absolute path, so the role installer can run from its own directory.
abspath() {
  case "$1" in
    /*) printf '%s\n' "$1" ;;
    *) printf '%s/%s\n' "$(pwd)" "$1" ;;
  esac
}

if [ $# -eq 0 ]; then usage >&2; exit 2; fi
case "$1" in
  -h|--help) usage; exit 0 ;;
  server|client) role=$1; shift ;;
  *) die "the first argument must be 'server' or 'client' (got '$1')" ;;
esac

while [ $# -gt 0 ]; do
  case "$1" in
    --config) config_src=${2:-}; shift 2 ;;
    --ca) ca_src=${2:-}; shift 2 ;;
    --version) version=${2:-}; shift 2 ;;
    --root) root=${2:-}; shift 2 ;;
    --base-url) base_url=${2:-}; base_given=1; shift 2 ;;
    -h|--help) usage; exit 0 ;;
    *) echo "unknown option: $1" >&2; usage >&2; exit 2 ;;
  esac
done

if [ "$role" = server ] && [ -n "$ca_src" ]; then die "--ca is for the client only"; fi
if [ -z "$config_src" ]; then die "--config is required (copy config.yml.example and fill it in)"; fi
if [ ! -f "$config_src" ]; then die "configuration file not found: $config_src"; fi
config_src=$(abspath "$config_src")
if [ -n "$ca_src" ]; then
  if [ ! -f "$ca_src" ]; then die "CA file not found: $ca_src"; fi
  ca_src=$(abspath "$ca_src")
fi
if [ -n "$root" ]; then
  mkdir -p "$root"
  root=$(cd "$root" && pwd)
fi

if [ -z "$root" ] && [ "$(id -u)" -ne 0 ]; then
  die "run as root: this installs a system service (or pass --root DIR to stage it)"
fi

case "$(uname -s)" in
  Linux) ;;
  *) die "only Linux is supported (this is $(uname -s))" ;;
esac
case "$(uname -m)" in
  x86_64|amd64) arch=amd64 ;;
  aarch64|arm64) arch=arm64 ;;
  *) die "unsupported architecture: $(uname -m) (release binaries exist for amd64 and arm64)" ;;
esac

for tool in curl sha256sum tar awk; do
  command -v "$tool" >/dev/null 2>&1 || die "$tool is required"
done

if [ "$base_given" -eq 1 ] && [ -z "$version" ]; then
  die "--version is required with --base-url"
fi

if [ -z "$version" ]; then
  # The release API answers with the tag of the latest published release.
  version=$(curl -fsSL "https://api.github.com/repos/$repo/releases/latest" \
    | sed -n 's/.*"tag_name": *"\([^"]*\)".*/\1/p' | head -n 1)
  if [ -z "$version" ]; then die "could not find the latest release; pass --version TAG"; fi
fi
# The tag goes into URLs and paths: accept only a version-like string.
if ! printf '%s\n' "$version" | grep -Eq '^v[0-9]+\.[0-9]+\.[0-9]+([.+-][0-9A-Za-z.+-]*)?$'; then
  die "not a release tag: $version (expected something like v0.1.0)"
fi

if [ "$role" = server ]; then asset="lipstickd-linux-$arch"; else asset="lipstick-linux-$arch"; fi

tmpdir=$(mktemp -d)
trap 'rm -rf "$tmpdir"' EXIT

echo "Installing lipstick $role $version for linux/$arch."

release_url="$base_url/releases/download/$version"
curl -fsSL -o "$tmpdir/$asset" "$release_url/$asset" || die "could not download $asset from $release_url"
curl -fsSL -o "$tmpdir/SHA256SUMS" "$release_url/SHA256SUMS" || die "could not download SHA256SUMS from $release_url"

# Verify only the line of this binary. A missing or ambiguous line is an error too.
line=$(awk -v f="$asset" '$2 == f' "$tmpdir/SHA256SUMS")
if [ -z "$line" ] || [ "$(printf '%s\n' "$line" | wc -l)" -ne 1 ]; then
  die "SHA256SUMS has no single entry for $asset"
fi
printf '%s\n' "$line" > "$tmpdir/check.txt"
if ! (cd "$tmpdir" && sha256sum -c check.txt >/dev/null 2>&1); then
  die "checksum of $asset does not match SHA256SUMS: not installing"
fi
echo "Checksum of $asset verified."

# The unit file and the installer come from the same tag as the binary.
mkdir "$tmpdir/src"
curl -fsSL -o "$tmpdir/source.tar.gz" "$base_url/archive/refs/tags/$version.tar.gz" \
  || die "could not download the source of $version"
tar -xzf "$tmpdir/source.tar.gz" -C "$tmpdir/src" --strip-components=1 --no-same-owner \
  || die "could not unpack the source of $version"

role_dir="$tmpdir/src/$role"
if [ ! -f "$role_dir/install.sh" ] || [ ! -f "$role_dir/lipstick-$role.service" ]; then
  die "release $version does not contain $role/install.sh and its service unit"
fi

set -- --config "$config_src" --binary "$tmpdir/$asset"
if [ -n "$ca_src" ]; then set -- "$@" --ca "$ca_src"; fi
if [ -n "$root" ]; then set -- "$@" --root "$root"; fi

# Not exec: the trap must still remove the temporary directory afterwards.
rc=0
(cd "$role_dir" && sh ./install.sh "$@") || rc=$?
exit "$rc"
