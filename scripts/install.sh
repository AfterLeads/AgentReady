#!/bin/sh
# Install the agentready binary from a GitHub release, after checking its SHA-256 checksum.
#
#   curl -fsSL https://raw.githubusercontent.com/AfterLeads/AgentReady/main/scripts/install.sh | sh
#   sh install.sh --version 1.0.0 --dir "$HOME/bin"
#
# Options:
#   --version X   the release to install (default: the latest release)
#   --dir D       where to put the binary (default: $AGENTREADY_INSTALL_DIR, else $HOME/.local/bin)
#   --help        show this text
# Environment:
#   AGENTREADY_BASE_URL   where the release files are (default: the project's GitHub releases); used for mirrors
#                         and tests
set -eu

repo="https://github.com/AfterLeads/AgentReady"
version=""
dir="${AGENTREADY_INSTALL_DIR:-${HOME:-.}/.local/bin}"

say() { printf '%s\n' "$*"; }
usage() {
	cat <<'USAGE'
Install agentready from a GitHub release, after checking its SHA-256 checksum.

  sh install.sh [--version X] [--dir D]

  --version X   the release to install (default: the latest release)
  --dir D       where to put the binary (default: $AGENTREADY_INSTALL_DIR, else $HOME/.local/bin)
USAGE
}
fail() { printf 'install: %s\n' "$*" >&2; exit 1; }

while [ $# -gt 0 ]; do
	case "$1" in
	--version) [ $# -ge 2 ] || fail "--version needs a value"; version="${2#v}"; shift 2 ;;
	--dir) [ $# -ge 2 ] || fail "--dir needs a value"; dir="$2"; shift 2 ;;
	--help | -h) usage; exit 0 ;;
	*) fail "unknown option $1 (see --help)" ;;
	esac
done

need() { command -v "$1" >/dev/null 2>&1 || fail "this script needs $1"; }
need uname
need tar
if command -v curl >/dev/null 2>&1; then
	fetch() { curl -fsSL --retry 3 -o "$2" "$1"; }
	final_url() { curl -fsSLI --retry 3 -o /dev/null -w '%{url_effective}' "$1"; }
elif command -v wget >/dev/null 2>&1; then
	fetch() { wget -q -O "$2" "$1"; }
	final_url() { wget -q --max-redirect=5 -S -O /dev/null "$1" 2>&1 | sed -n 's/^ *[Ll]ocation: *//p' | tail -n 1 | tr -d '\r'; }
else
	fail "this script needs curl or wget"
fi
if command -v sha256sum >/dev/null 2>&1; then
	sha() { sha256sum "$1" | cut -d' ' -f1; }
elif command -v shasum >/dev/null 2>&1; then
	sha() { shasum -a 256 "$1" | cut -d' ' -f1; }
else
	fail "this script needs sha256sum or shasum to check the download"
fi

case "$(uname -s)" in
Linux) os=linux ;;
Darwin) os=darwin ;;
*) fail "unsupported system $(uname -s); on Windows use install.ps1" ;;
esac
case "$(uname -m)" in
x86_64 | amd64) arch=amd64 ;;
aarch64 | arm64) arch=arm64 ;;
*) fail "unsupported processor $(uname -m)" ;;
esac

if [ -z "$version" ]; then
	[ -z "${AGENTREADY_BASE_URL:-}" ] || fail "--version is required with AGENTREADY_BASE_URL"
	tag_url="$(final_url "$repo/releases/latest")" || fail "could not find the latest release"
	version="${tag_url##*/}"
	version="${version#v}"
	case "$version" in
	[0-9]*) ;;
	*) fail "could not find the latest release (got '$tag_url')" ;;
	esac
fi
base="${AGENTREADY_BASE_URL:-$repo/releases/download/v$version}"
name="agentready_${version}_${os}_${arch}"

tmp="$(mktemp -d 2>/dev/null || mktemp -d -t agentready)"
trap 'rm -rf "$tmp"' EXIT INT TERM

say "Downloading agentready $version for $os/$arch"
fetch "$base/$name.tar.gz" "$tmp/$name.tar.gz" || fail "download failed: $base/$name.tar.gz"
fetch "$base/SHA256SUMS" "$tmp/SHA256SUMS" || fail "download failed: $base/SHA256SUMS"

want="$(awk -v f="$name.tar.gz" '$2 == f { print $1 }' "$tmp/SHA256SUMS")"
[ -n "$want" ] || fail "SHA256SUMS has no line for $name.tar.gz"
got="$(sha "$tmp/$name.tar.gz")"
[ "$want" = "$got" ] || fail "checksum mismatch for $name.tar.gz: expected $want, got $got; nothing was installed"
say "Checksum verified ($got)"

tar -xzf "$tmp/$name.tar.gz" -C "$tmp"
[ -f "$tmp/$name/agentready" ] || fail "the archive has no $name/agentready"
mkdir -p "$dir"
cp "$tmp/$name/agentready" "$dir/agentready.new"
chmod 0755 "$dir/agentready.new"
mv -f "$dir/agentready.new" "$dir/agentready"
say "Installed $dir/agentready"
"$dir/agentready" version || fail "the installed binary does not run"
case ":${PATH:-}:" in
*":$dir:"*) ;;
*) say "Add $dir to your PATH to run agentready from any folder." ;;
esac
