#!/bin/sh
# Installs lipstick from a published release, as a systemd service.
#
#   sh install.sh server [--config FILE] [--version TAG] [--root DIR]
#   sh install.sh client [--config FILE] [--ca FILE] [--version TAG] [--root DIR]
#
# Without --config, the installer asks the questions and writes the configuration file.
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
#   --config FILE   the configuration to install. If it is left out, the installer asks
#                   the questions, writes the file, and installs it.
#   --ca FILE       client only: PEM file of the server certificate or its CA.
#   --version TAG   release to install, for example v0.1.0. Default: the latest release.
#   --root DIR      install under DIR instead of /, with no user, service or start. For
#                   staging and tests.
#   --base-url URL  where releases are downloaded from. Default: https://github.com/onnasoft/lipstick.
#                   With a different base URL, --version is required.
#
# Needs: curl, sha256sum, tar, awk, and (unless --root) root, systemd and useradd.
# The server also needs a PostgreSQL database. NATS is needed only for a cluster.
set -eu

repo=onnasoft/lipstick
base_url=https://github.com/$repo
role=""
config_src=""
ca_src=""
version=""
root=""
base_given=0

# Where the answers come from. Run from a file (sh install.sh), they come from stdin. Piped in
# (curl ... | sh -s -- server), stdin is the script itself, so they come from the terminal.
if [ -f "$0" ]; then
  answer_in=/dev/stdin
else
  answer_in=/dev/tty
fi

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

# ---- Configuration wizard -------------------------------------------------------------
# Each question sets `answer`. An empty answer takes the default in brackets.

answer=""
wizard_out=""
wizard_ca=""
wizard_client_domain=""
wizard_tunnel_host=""
wizard_port=""

# restore_echo turns the terminal echo back on, if a hidden answer turned it off.
restore_echo() {
  stty echo <"$answer_in" 2>/dev/null || true
}

# ask PROMPT DEFAULT
ask() {
  if [ -n "$2" ]; then printf '%s [%s]: ' "$1" "$2" >&2; else printf '%s: ' "$1" >&2; fi
  if ! IFS= read -r answer <"$answer_in"; then
    echo >&2
    die "no answers to the questions: run the installer from a terminal, or pass --config"
  fi
  if [ -z "$answer" ]; then answer=$2; fi
}

# ask_required PROMPT DEFAULT: asks again until the answer is not empty.
ask_required() {
  while :; do
    ask "$1" "$2"
    if [ -n "$answer" ]; then return 0; fi
    echo "  this value is required." >&2
  done
}

# ask_secret PROMPT: a hidden answer, asked again until it is not empty.
ask_secret() {
  while :; do
    printf '%s: ' "$1" >&2
    stty -echo <"$answer_in" 2>/dev/null || true
    if ! IFS= read -r answer <"$answer_in"; then
      restore_echo; echo >&2
      die "no answers to the questions: run the installer from a terminal, or pass --config"
    fi
    restore_echo
    echo >&2
    if [ -n "$answer" ]; then return 0; fi
    echo "  this value is required." >&2
  done
}

# ask_port PROMPT DEFAULT: a TCP port from 1 to 65535.
ask_port() {
  while :; do
    ask "$1" "$2"
    case "$answer" in
      ''|*[!0-9]*) echo "  a port is a number from 1 to 65535." >&2; continue ;;
    esac
    if [ "$answer" -ge 1 ] && [ "$answer" -le 65535 ]; then return 0; fi
    echo "  a port is a number from 1 to 65535." >&2
  done
}

# ask_choice PROMPT DEFAULT OPTION...: one of the listed words.
ask_choice() {
  prompt=$1; default=$2; shift 2
  while :; do
    ask "$prompt" "$default"
    for opt in "$@"; do
      if [ "$answer" = "$opt" ]; then return 0; fi
    done
    echo "  choose one of: $*" >&2
  done
}

# ask_domain PROMPT DEFAULT: a domain name such as home.arpa or app.home.arpa.
ask_domain() {
  while :; do
    ask "$1" "$2"
    if printf '%s\n' "$answer" | grep -Eq '^([a-z0-9]([a-z0-9-]{0,61}[a-z0-9])?\.)+[a-z]{2,63}$'; then return 0; fi
    echo "  a domain name such as home.arpa or app.home.arpa (lowercase letters, digits and hyphens)." >&2
  done
}

# yaml_quote VALUE prints VALUE for a double-quoted YAML string.
yaml_quote() {
  printf '%s' "$1" | sed 's/\\/\\\\/g; s/"/\\"/g'
}

# ask_output DEFAULT: where to write the file. An existing file needs a yes.
ask_output() {
  ask_required "File to save the configuration in" "$1"
  wizard_out=$answer
  if [ -e "$wizard_out" ]; then
    ask "$wizard_out already exists. Overwrite it? (y/N)" "n"
    case "$answer" in
      y|Y|yes|Yes|YES) ;;
      *) die "not overwriting $wizard_out" ;;
    esac
  fi
}

# write_config FILE: stdin becomes FILE, readable only by its owner.
write_config() {
  (umask 077 && cat > "$1")
  echo "Configuration written to $1." >&2
}

wizard_server() {
  echo "Server configuration. Press Enter to accept the default in brackets." >&2
  ask_port "Public port for visitors and tunnel clients (HTTPS)" 5050; proxy_port=$answer
  ask_domain "Intranet domain of this server (its tunnel will be connect.<domain>)" home.arpa; root_domain=$answer
  tunnel_host="connect.$root_domain"
  ask_domain "Domain of the first client (for example app.<domain>)" "app.$root_domain"; client_domain=$answer
  ask_required "PostgreSQL: host" localhost; db_host=$answer
  ask_port "PostgreSQL: port" 5432; db_port=$answer
  ask_required "PostgreSQL: user" postgres; db_user=$answer
  ask_secret "PostgreSQL: password"; db_pass=$answer
  ask_required "PostgreSQL: database name" lipstick; db_name=$answer
  ask_choice "PostgreSQL: SSL mode (disable, allow, prefer, require, verify-ca, verify-full)" disable \
    disable allow prefer require verify-ca verify-full
  db_ssl=$answer
  ask_choice "PostgreSQL: create the database if it does not exist? (needs the CREATEDB permission) y/n" y y n
  if [ "$answer" = y ]; then db_create=true; else db_create=false; fi
  ask_choice "Is this a single instance? y = yes (no NATS needed); n = it is part of a cluster" y y n
  single=$answer

  nats_yaml=""
  if [ "$single" = n ]; then
    echo "A cluster needs NATS with TLS and a token. All its servers share the same database and certificate." >&2
    ask_required "Address other servers use to reach this one (host:port)" ""; advertise=$answer
    ask_required "NATS: URL (tls://...)" tls://nats.internal:4222; nats_url=$answer
    ask_secret "NATS: access token"; nats_token=$answer
    nats_yaml="nats:
  url: \"$(yaml_quote "$nats_url")\"
  token: \"$(yaml_quote "$nats_token")\"

cluster:
  advertise_address: \"$(yaml_quote "$advertise")\""
  fi
  ask_output ./config.yml
  wizard_client_domain=$client_domain
  wizard_tunnel_host=$tunnel_host
  wizard_port=$proxy_port

  write_config "$wizard_out" <<EOF
# Generated by install.sh. Review it before installing.
proxy:
  address: ":$proxy_port"
  tunnel_host: "$(yaml_quote "$tunnel_host")"

# The admin API listens on the local machine only.
admin:
  address: "127.0.0.1:5051"

# Relative to this file: the installer places them in /etc/lipstick/certs.
# If they do not exist, the server creates a self-signed certificate at startup
# (a cluster does not create one: copy the same certificate to every server).
tls:
  certificate_path: "certs/server.crt"
  key_path: "certs/server.key"

database:
  host: "$(yaml_quote "$db_host")"
  port: $db_port
  user: "$(yaml_quote "$db_user")"
  password: "$(yaml_quote "$db_pass")"
  database: "$(yaml_quote "$db_name")"
  ssl_mode: "$db_ssl"
  backup_dir: backups
  create: $db_create

$nats_yaml

logging:
  format: text
EOF
}

wizard_client() {
  echo "Client configuration. Press Enter to accept the default in brackets." >&2
  ask_domain "Domain this client serves (for example app.home.arpa)" ""; domain=$answer
  ask_secret "Domain key (api_secret), the one you created in the server panel"; api_secret=$answer
  ask_required "Tunnel of the server (https://connect.<domain>:5050)" https://connect.home.arpa:5050; server_url=$answer
  ask_required "Local service to expose (host:port)" 127.0.0.1:8082; proxy_pass=$answer
  ask "Server CA certificate (path; leave empty if the server uses a certificate from a public CA)" ""
  wizard_ca=$answer
  ask_output ./config.yml

  write_config "$wizard_out" <<EOF
# Generated by install.sh. Review it before installing.
domain: "$(yaml_quote "$domain")"
api_secret: "$(yaml_quote "$api_secret")"
server_url: "$(yaml_quote "$server_url")"
proxy_pass:
  - "$(yaml_quote "$proxy_pass")"
EOF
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

# Check the release before asking anything: an installer without --binary builds from
# source, and the questions would be wasted.
if ! grep -q -e '--binary)' "$role_dir/install.sh"; then
  die "release $version has an installer that builds from source, not one that takes --binary. Install from the source tree instead: cd $role && sudo env \"PATH=\$PATH\" sh install.sh --config FILE (needs Go), or use a release published with this installer."
fi

# Without --config, the wizard asks the questions and writes the file.
if [ -z "$config_src" ]; then
  wizard_"$role"
  config_src=$wizard_out
  if [ "$role" = client ] && [ -n "$wizard_ca" ]; then ca_src=$wizard_ca; fi
fi
if [ ! -f "$config_src" ]; then die "configuration file not found: $config_src"; fi
config_src=$(abspath "$config_src")
if [ -n "$ca_src" ]; then
  if [ ! -f "$ca_src" ]; then die "CA file not found: $ca_src"; fi
  ca_src=$(abspath "$ca_src")
fi

set -- --config "$config_src" --binary "$tmpdir/$asset"
if [ -n "$ca_src" ]; then set -- "$@" --ca "$ca_src"; fi
if [ -n "$root" ]; then set -- "$@" --root "$root"; fi

# show_client_command creates the first client's domain, with a new key, and prints how to
# connect a client to this server.
show_client_command() {
  echo ""
  echo "Creating the domain $wizard_client_domain on this server..."
  out=$(runuser -u lipstick -- /usr/bin/lipstick -c /etc/lipstick/config.yml domain create -name "$wizard_client_domain" 2>&1) || true
  key=$(printf '%s\n' "$out" | sed -n 's/^key: //p')
  if [ -z "$key" ]; then
    echo "The domain was not created. Output of the server:" >&2
    printf '%s\n' "$out" >&2
    echo "Create it by hand: runuser -u lipstick -- /usr/bin/lipstick -c /etc/lipstick/config.yml domain create -name $wizard_client_domain" >&2
    return 0
  fi
  # The port is always written: without it the client would use 443.
  port_part=":$wizard_port"
  cat <<EOF

Lipstick is running. To connect a client:

  1. Copy the server certificate to the client machine. It is the CA of this server:
       /etc/lipstick/certs/server.crt

  2. On the client machine, run the installer and answer:
       curl -fsSL https://raw.githubusercontent.com/$repo/$version/install.sh | sudo sh -s -- client
       domain:       $wizard_client_domain
       key:          $key
       server:       https://$wizard_tunnel_host$port_part
       CA file:      server.crt (the file from step 1)

  Or run the client directly, without the installer:
       lipstick-client -d $wizard_client_domain -s https://$wizard_tunnel_host$port_part -k $key -p 127.0.0.1:8082 -ca server.crt

Intranet DNS: point $wizard_tunnel_host and $wizard_client_domain to this server's address.
The key is shown only here. Keep it.
EOF
}

# Not exec: the trap must still remove the temporary directory afterwards.
rc=0
(cd "$role_dir" && sh ./install.sh "$@") || rc=$?
if [ "$rc" -eq 0 ] && [ "$role" = server ] && [ -z "$root" ] && [ -n "$wizard_client_domain" ]; then
  show_client_command
fi
exit "$rc"
