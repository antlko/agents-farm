#!/bin/sh
# Agent Farm worker installer. Served by your farm at __PUBLIC_URL__/install.sh
#
#   Connect a new worker:
#     curl -fsSL __PUBLIC_URL__/install.sh | sh -s -- --token reg_...
#   Update the program (and restart the service) without a token:
#     curl -fsSL __PUBLIC_URL__/install.sh | sh
#
# It installs farm-node into ~/.local/bin without sudo and checks the download
# against the farm's SHA256SUMS. If that folder is not on your PATH, it adds one
# line to your shell startup file (`farm-node uninstall` takes it out again).
# Then, if you passed --token, it starts `farm-node setup`, which asks its
# questions in this terminal.
set -eu

SERVER='__PUBLIC_URL__'
BIN_DIR="${HOME}/.local/bin"
BIN="${BIN_DIR}/farm-node"

say() { printf '%s\n' "$*"; }
die() {
  printf 'Error: %s\n' "$1" >&2
  [ $# -gt 1 ] && printf '%s\n' "$2" >&2
  exit 1
}

# The lines added to shell startup files. `farm-node uninstall` removes exactly
# these, so keep them in step with internal/node/cli/pathrc.go.
PATH_LINE='export PATH="$HOME/.local/bin:$PATH" # added by the farm-node installer'
FISH_LINE='set -gx PATH "$HOME/.local/bin" $PATH # added by the farm-node installer'
path_hint=''

add_line() { # file line
  if [ -f "$1" ] && grep -qxF "$2" "$1"; then
    return 0
  fi
  mkdir -p "$(dirname "$1")" || return 1
  if [ -s "$1" ] && [ -n "$(tail -c 1 "$1")" ]; then
    printf '\n' >>"$1" || return 1
  fi
  printf '%s\n' "$2" >>"$1" || return 1
}

add_to() { # file line
  if add_line "$1" "$2"; then
    say "Added ${BIN_DIR} to your PATH in $1"
  else
    say "Could not write $1. Add this line to your shell startup file yourself:"
    say "  $2"
  fi
}

# A script run by `curl | sh` cannot change the terminal that started it, so
# this covers new terminals and path_hint tells what to run in the current one.
ensure_on_path() {
  case ":${PATH}:" in *":${BIN_DIR}:"*) return 0 ;; esac
  say "${BIN_DIR} is not on your PATH yet."
  now='export PATH="$HOME/.local/bin:$PATH"'
  case "${SHELL:-}" in
    */zsh) add_to "${ZDOTDIR:-$HOME}/.zshrc" "$PATH_LINE" ;;
    */bash)
      add_to "${HOME}/.bashrc" "$PATH_LINE"
      # Login shells (macOS Terminal, ssh) read the first of these that exists.
      if [ -f "${HOME}/.bash_profile" ]; then
        add_to "${HOME}/.bash_profile" "$PATH_LINE"
      elif [ -f "${HOME}/.bash_login" ]; then
        add_to "${HOME}/.bash_login" "$PATH_LINE"
      else
        add_to "${HOME}/.profile" "$PATH_LINE"
      fi
      ;;
    */fish)
      add_to "${XDG_CONFIG_HOME:-$HOME/.config}/fish/conf.d/farm-node.fish" "$FISH_LINE"
      now='set -gx PATH "$HOME/.local/bin" $PATH'
      ;;
    *) add_to "${HOME}/.profile" "$PATH_LINE" ;;
  esac
  path_hint="New terminals will find farm-node. In this one, first run:  ${now}"
}

show_path_hint() {
  if [ -n "$path_hint" ]; then say "$path_hint"; fi
}

# Everything runs from main, called on the last line, so sh has read the whole
# script before it starts: a cut-off download does nothing.
main() {

# 1. Platform
case "$(uname -s)" in
  Linux) os=linux ;;
  Darwin) os=darwin ;;
  *) die "This installer supports Linux and macOS (got $(uname -s))." \
         "On Windows, open an Ubuntu (WSL2) terminal and run the same command there." ;;
esac
case "$(uname -m)" in
  x86_64 | amd64) arch=amd64 ;;
  aarch64 | arm64) arch=arm64 ;;
  *) die "This installer supports amd64 and arm64 (got $(uname -m))." ;;
esac
name="farm-node-${os}-${arch}"

# 2. Tools
command -v curl >/dev/null 2>&1 || die "curl is not installed." "Install curl, then run this command again."
if command -v sha256sum >/dev/null 2>&1; then
  sha256() { sha256sum "$1" | awk '{print $1}'; }
elif command -v shasum >/dev/null 2>&1; then
  sha256() { shasum -a 256 "$1" | awk '{print $1}'; }
else
  die "Neither sha256sum nor shasum is available, so the download cannot be verified."
fi
[ -n "${HOME:-}" ] || die "HOME is not set."
if [ "$(id -u)" = "0" ]; then
  die "Do not run the installer as root." "Run it as the user that should run the worker (no sudo needed)."
fi

# 3. Do we have a token? Only then do we run setup afterwards.
have_token=0
for a in "$@"; do
  case "$a" in --token | --token=*) have_token=1 ;; esac
done

# 4. Download and verify
tmp="$(mktemp -d 2>/dev/null || mktemp -d -t farm-node)"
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

# 5. Install without sudo; replace atomically so a running worker is not disturbed
mkdir -p "$BIN_DIR"
chmod 755 "${tmp}/${name}"
mv -f "${tmp}/${name}" "${BIN}.new"
mv -f "${BIN}.new" "$BIN"
say "Installed ${BIN}"

ensure_on_path

# 6. Set up, or just update
if [ "$have_token" = "1" ]; then
  say "Starting setup ..."
  rm -rf "$tmp" # exec does not run the exit trap
  trap - EXIT INT TERM
  rc=0
  "$BIN" setup --server "$SERVER" "$@" || rc=$?
  show_path_hint
  exit "$rc"
fi

say "Updated farm-node to the version of ${SERVER}."
# `service status` exits 0 when the service runs, 3 when it is installed but
# stopped, and 1 when there is no service.
rc=0
"$BIN" service status >/dev/null 2>&1 || rc=$?
if [ "$rc" = "0" ] || [ "$rc" = "3" ]; then
  "$BIN" service stop >/dev/null 2>&1 || true
  if "$BIN" service start; then
    say "The worker service was restarted."
  else
    say "Could not restart the service. Run: farm-node service start"
  fi
else
  say "No worker service is installed on this machine."
  say "To connect this machine, create a token in the dashboard (Control room > Connect worker) and run the command shown there."
fi
show_path_hint
}

main "$@"
