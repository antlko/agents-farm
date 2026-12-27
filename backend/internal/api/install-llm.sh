#!/bin/sh
# Agent Farm model machine installer for Linux and macOS. Served by your farm at
# __PUBLIC_URL__/install-llm.sh
#
#   Connect this machine (the model server must run here):
#     curl -fsSL __PUBLIC_URL__/install-llm.sh | sh -s -- --token lreg_...
#   Update the program without a token:
#     curl -fsSL __PUBLIC_URL__/install-llm.sh | sh
#
# It installs farm-llm into ~/.local/bin without sudo and checks the download
# against the farm's SHA256SUMS. With --token it connects this machine and then
# runs farm-llm in this terminal: leave the window open. There is no autostart on
# Linux and macOS: start it again with `farm-llm run`.
# Other flags go to `farm-llm setup`: --name, --model-app, --model-port, ...
set -eu

SERVER='__PUBLIC_URL__'

say() { printf '%s\n' "$*"; }
die() {
  printf 'Error: %s\n' "$1" >&2
  [ $# -gt 1 ] && printf '%s\n' "$2" >&2
  exit 1
}

[ -n "${HOME:-}" ] || die "HOME is not set."
BIN_DIR="${HOME}/.local/bin"
BIN="${BIN_DIR}/farm-llm"

path_hint=''
ensure_on_path() {
  case ":${PATH}:" in *":${BIN_DIR}:"*) return 0 ;; esac
  path_hint="${BIN_DIR} is not on your PATH. To run farm-llm later by its name, first run:  export PATH=\"\$HOME/.local/bin:\$PATH\""
}

# Everything runs from main, called on the last line, so sh has read the whole
# script before it starts: a cut-off download does nothing.
main() {

# 1. Platform
case "$(uname -s)" in
  Linux) os=linux ;;
  Darwin) os=darwin ;;
  *) die "This installer supports Linux and macOS (got $(uname -s))." \
         "On Windows, use the PowerShell command of the same dialog." ;;
esac
case "$(uname -m)" in
  x86_64 | amd64) arch=amd64 ;;
  aarch64 | arm64) arch=arm64 ;;
  *) die "This installer supports amd64 and arm64 (got $(uname -m))." ;;
esac
name="farm-llm-${os}-${arch}"

# 2. Tools
command -v curl >/dev/null 2>&1 || die "curl is not installed." "Install curl, then run this command again."
if command -v sha256sum >/dev/null 2>&1; then
  sha256() { sha256sum "$1" | awk '{print $1}'; }
elif command -v shasum >/dev/null 2>&1; then
  sha256() { shasum -a 256 "$1" | awk '{print $1}'; }
else
  die "Neither sha256sum nor shasum is available, so the download cannot be verified."
fi
if [ "$(id -u)" = "0" ]; then
  die "Do not run the installer as root." "Run it as the user that runs the model server (no sudo needed)."
fi

have_token=0
home_val=''
prev=''
for a in "$@"; do
  case "$a" in --token | --token=*) have_token=1 ;; esac
  case "$prev" in --home) home_val="$a" ;; esac
  case "$a" in --home=*) home_val="${a#--home=}" ;; esac
  prev="$a"
done

# 3. Download and verify
tmp="$(mktemp -d 2>/dev/null || mktemp -d -t farm-llm)"
trap 'rm -rf "$tmp"' EXIT INT TERM

say "Downloading ${name} from ${SERVER} ..."
curl -fsSL "${SERVER}/dl/${name}" -o "${tmp}/${name}" ||
  die "Could not download ${name} from ${SERVER}." \
      "Check that the address is reachable from this machine (for example, Tailscale is connected)."
curl -fsSL "${SERVER}/dl/SHA256SUMS" -o "${tmp}/SHA256SUMS" ||
  die "Could not download the checksum list from ${SERVER}."

want="$(awk -v f="$name" '{ n = $2; sub(/^\*/, "", n); if (n == f) { print $1; exit } }' "${tmp}/SHA256SUMS")"
[ -n "$want" ] || die "The farm's checksum list has no entry for ${name}."
got="$(sha256 "${tmp}/${name}")"
[ "$want" = "$got" ] || die "The download does not match its checksum (expected ${want}, got ${got})." \
                           "Nothing was installed. Run the command again; if it keeps failing, rebuild the farm."

# 4. Install without sudo; replace atomically
mkdir -p "$BIN_DIR"
chmod 755 "${tmp}/${name}"
mv -f "${tmp}/${name}" "${BIN}.new"
mv -f "${BIN}.new" "$BIN"
say "Installed ${BIN}"
ensure_on_path

# 5. Connect and run, or just update
if [ "$have_token" = "1" ]; then
  say "Connecting this machine ..."
  rm -rf "$tmp" # exec does not run the exit trap
  trap - EXIT INT TERM
  rc=0
  "$BIN" setup --server "$SERVER" --no-start "$@" || rc=$?
  if [ "$rc" != "0" ]; then
    [ -z "$path_hint" ] || say "$path_hint"
    exit "$rc"
  fi
  say "Running farm-llm. Leave this window open; stop it with Ctrl+C."
  [ -z "$path_hint" ] || say "$path_hint"
  # the data folder of setup is the data folder of run
  if [ -n "$home_val" ]; then exec "$BIN" run --home "$home_val"; fi
  exec "$BIN" run
fi

say "Updated farm-llm to the version of ${SERVER}."
say "If it is running, stop it (Ctrl+C in its window) and start it again with: farm-llm run"
[ -z "$path_hint" ] || say "$path_hint"
}

main "$@"
