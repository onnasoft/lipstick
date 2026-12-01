#!/bin/sh
# Installs the lipstick server as a systemd service.
#
# Usage (as root, from the server/ directory):
#   sh install.sh [--config FILE] [--binary FILE] [--admin-binary FILE] [--root DIR]
#
#   --config FILE        configuration to install (default: ./config.yml)
#   --binary FILE        the server binary (lipstickd) to install. Without it, it is built
#                        from this source tree, which needs Go.
#   --admin-binary FILE  the administration tool (lipstick) to install. Without it, it is
#                        built from ../cli.
#   --root DIR     install under DIR instead of /. For staging and tests: no user
#                  is created, no service is enabled, and no ownership is set.
#
# The configuration is validated first. If it is not valid, nothing is installed.
# The top-level install.sh uses --binary with a release binary whose checksum it verified.
set -eu

app=lipstick
# The systemd unit has its own name, and the server binary is lipstickd. The configuration,
# the state directory and the service user keep the name lipstick.
unit=lipstick-server
bin=lipstickd
admin_bin=lipstick
config_src=config.yml
binary_src=""
admin_binary_src=""
root=""

usage() {
  sed -n '2,15p' "$0" | sed 's/^# \{0,1\}//'
}

while [ $# -gt 0 ]; do
  case "$1" in
    --config) config_src=$2; shift 2 ;;
    --binary) binary_src=$2; shift 2 ;;
    --admin-binary) admin_binary_src=$2; shift 2 ;;
    --root) root=$2; shift 2 ;;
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
if [ ! -f "$unit.service" ] || [ ! -f "$config_src" ]; then
  echo "Run this from server/, and make sure the configuration file exists." >&2
  echo "Copy config.yml.example to config.yml and fill in the values first." >&2
  exit 1
fi
if [ -n "$binary_src" ] && [ ! -f "$binary_src" ]; then
  echo "Binary not found: $binary_src" >&2
  exit 1
fi
if [ -n "$admin_binary_src" ] && [ ! -f "$admin_binary_src" ]; then
  echo "Binary not found: $admin_binary_src" >&2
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
  install -m 0755 "$binary_src" "$tmpdir/$bin"
else
  go build -trimpath -o "$tmpdir/$bin" .
fi
if [ -n "$admin_binary_src" ]; then
  install -m 0755 "$admin_binary_src" "$tmpdir/$admin_bin"
else
  go build -trimpath -o "$tmpdir/$admin_bin" ../cli
fi

# Validate before touching the system. -check loads and validates the file and
# exits without opening anything.
if ! "$tmpdir/$bin" -c "$config_src" -check; then
  echo "The configuration is not valid. Nothing was installed." >&2
  exit 1
fi

conf_dir="${root}/etc/$app"
state_dir="${root}/var/lib/$app"

if [ "$staging" -eq 0 ]; then
  if ! id "$app" >/dev/null 2>&1; then
    useradd --system --no-create-home --shell /usr/sbin/nologin "$app"
  fi
  if systemctl is-active --quiet "$unit"; then
    systemctl stop "$unit"
  fi
fi

install -D -m 0755 "$tmpdir/$bin" "${root}/usr/bin/$bin"
install -D -m 0755 "$tmpdir/$admin_bin" "${root}/usr/bin/$admin_bin"
install -d -m 0750 "$conf_dir"
install -d -m 0750 "$conf_dir/certs"
# The state directory is the service's working directory: secret.key and backups/ go here.
install -d -m 0750 "$state_dir"
# The configuration holds secrets: readable by root and the service user only.
# When the configuration is already the installed one, there is nothing to copy (install would
# refuse a file onto itself).
if [ "$config_src" != "$conf_dir/config.yml" ]; then
  install -m 0640 "$config_src" "$conf_dir/config.yml"
else
  chmod 0640 "$conf_dir/config.yml"
fi
install -D -m 0644 "$unit.service" "${root}/etc/systemd/system/$unit.service"

if [ "$staging" -eq 0 ]; then
  chown root:"$app" "$conf_dir" "$conf_dir/config.yml"
  chown "$app:$app" "$conf_dir/certs" "$state_dir"
  systemctl daemon-reload
  systemctl enable --now "$unit"
  systemctl --no-pager status "$unit" || true
else
  echo "Staged under $root. Nothing was enabled."
fi

echo "Installed $app. Configuration: $conf_dir/config.yml"
