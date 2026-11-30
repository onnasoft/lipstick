#!/bin/sh
# Installs the lipstick client as a systemd service. The service runs every domain that is
# registered with `lipstick-client add`, one process per domain, and restarts them when they die.
#
# Usage (as root, from the client/ directory):
#   sh install.sh [--binary FILE] [--root DIR]
#
#   --binary FILE  an already built or downloaded lipstick-client binary to install. Without it,
#                  the binary is built from this source tree, which needs Go.
#   --root DIR     install under DIR instead of /. For staging and tests: no user is created,
#                  no service is enabled, and no ownership is set.
#
# The client takes no configuration here: register each domain with
#   lipstick-client add -d DOMAIN -k KEY -s https://SERVER:PORT -p HOST:PORT -ca /abs/server.crt
set -eu

app=lipstick-client
unit=lipstick-client
binary_src=""
root=""

usage() {
  sed -n '2,15p' "$0" | sed 's/^# \{0,1\}//'
}

while [ $# -gt 0 ]; do
  case "$1" in
    --binary) binary_src=$2; shift 2 ;;
    --root) root=$2; shift 2 ;;
    --config|--ca)
      echo "The client installs no configuration: register its domains with: lipstick-client add" >&2
      exit 2 ;;
    -h|--help) usage; exit 0 ;;
    *) echo "unknown option: $1" >&2; usage >&2; exit 2 ;;
  esac
done

staging=0
if [ -n "$root" ]; then staging=1; fi

if [ "$staging" -eq 0 ] && [ "$(id -u)" -ne 0 ]; then
  echo "Run as root: this script installs a system service." >&2
  exit 1
fi
if [ ! -f "$unit.service" ]; then
  echo "Run this from client/: $unit.service is missing." >&2
  exit 1
fi
if [ -n "$binary_src" ] && [ ! -f "$binary_src" ]; then
  echo "Binary not found: $binary_src" >&2
  exit 1
fi
if [ -z "$binary_src" ] && [ ! -f main.go ]; then
  echo "No --binary given, and there is no main.go here to build from." >&2
  exit 1
fi

# Build into a private temporary directory. A fixed path in /tmp can be
# replaced by another user through a symlink.
tmpdir=$(mktemp -d)
trap 'rm -rf "$tmpdir"' EXIT
if [ -n "$binary_src" ]; then
  install -m 0755 "$binary_src" "$tmpdir/$app"
else
  go build -trimpath -o "$tmpdir/$app" ./
fi

conf_dir="${root}/etc/$app"
state_dir="${root}/var/lib/$app"
registry="$conf_dir/domains.json"

if [ "$staging" -eq 0 ]; then
  if ! id "$app" >/dev/null 2>&1; then
    useradd --system --no-create-home --shell /usr/sbin/nologin "$app"
  fi
  if systemctl is-active --quiet "$unit"; then
    systemctl stop "$unit"
  fi
fi

install -D -m 0755 "$tmpdir/$app" "${root}/usr/bin/$app"
install -d -m 0750 "$conf_dir"
install -d -m 0750 "$state_dir"
# The registry holds the keys of the domains: readable by root and the service only.
if [ ! -f "$registry" ]; then
  (umask 027 && printf '[]\n' > "$registry")
fi
install -D -m 0644 "$unit.service" "${root}/etc/systemd/system/$unit.service"

if [ "$staging" -eq 0 ]; then
  chown root:"$app" "$conf_dir" "$registry"
  chown "$app:$app" "$state_dir"
  systemctl daemon-reload
  systemctl enable --now "$unit"
  systemctl --no-pager status "$unit" || true
else
  echo "Staged under $root. Nothing was enabled."
fi

cat <<MSG

Installed $app. Register a domain the server gave you, for example:
  sudo $app add -d app.example.com -k KEY -s https://SERVER:5050 -p 127.0.0.1:8082 -ca /path/to/server.crt
Then check it with:
  $app list
  $app logs -d app.example.com
MSG
