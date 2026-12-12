#!/bin/sh
# Installs fiso on macOS, Linux and FreeBSD:
#   curl -fsSL https://raw.githubusercontent.com/lhladky/fiso/main/install.sh | sh
# FISO_VERSION=v0.1.0 picks a version, FISO_INSTALL_DIR the folder (default ~/.local/bin).
set -eu

base=${FISO_BASE_URL:-https://github.com/lhladky/fiso/releases}
if [ -n "${FISO_VERSION:-}" ]; then url="$base/download/$FISO_VERSION"; else url="$base/latest/download"; fi
dir=${FISO_INSTALL_DIR:-$HOME/.local/bin}

fail() { echo "fiso install: $*" >&2; exit 1; }

case $(uname -s) in
  Darwin) os=darwin ;;
  Linux) os=linux ;;
  FreeBSD) os=freebsd ;;
  *) fail "unsupported system $(uname -s); on Windows use install.ps1" ;;
esac
case $(uname -m) in
  x86_64 | amd64) arch=amd64 ;;
  arm64 | aarch64) arch=arm64 ;;
  i386 | i686) arch=386 ;;
  *) fail "unsupported CPU $(uname -m)" ;;
esac
asset=fiso-$os-$arch

if command -v curl >/dev/null; then
  get() { curl -fsSL -o "$2" "$1"; }
elif command -v wget >/dev/null; then
  get() { wget -qO "$2" "$1"; }
else
  fail "needs curl or wget"
fi

tmp=$(mktemp -d)
trap 'rm -rf "$tmp"' EXIT
echo "Downloading $asset..."
get "$url/$asset" "$tmp/fiso" || fail "download failed: $url/$asset (no build for $os/$arch?)"
get "$url/sha256sums.txt" "$tmp/sums" || fail "download failed: $url/sha256sums.txt"

want=$(awk -v a="$asset" '{ sub(/^\*/, "", $2) } $2 == a { print $1 }' "$tmp/sums")
if command -v sha256sum >/dev/null; then
  have=$(sha256sum "$tmp/fiso" | awk '{print $1}')
elif command -v shasum >/dev/null; then
  have=$(shasum -a 256 "$tmp/fiso" | awk '{print $1}')
else
  have=$(sha256 -q "$tmp/fiso")
fi
[ -n "$want" ] && [ "$want" = "$have" ] || fail "checksum mismatch for $asset"

mkdir -p "$dir"
chmod +x "$tmp/fiso"
mv "$tmp/fiso" "$dir/fiso"
[ "$os" = darwin ] && xattr -d com.apple.quarantine "$dir/fiso" 2>/dev/null || true
echo "Installed $("$dir/fiso" version) to $dir/fiso"

case ":$PATH:" in
  *":$dir:"*) ;;
  *)
    case ${SHELL:-} in
      */zsh) rc=$HOME/.zshrc ;;
      */bash) if [ "$os" = darwin ]; then rc=$HOME/.bash_profile; else rc=$HOME/.bashrc; fi ;;
      *) rc=$HOME/.profile ;;
    esac
    line="export PATH=\"$dir:\$PATH\""
    grep -qsF "$line" "$rc" || printf '\n# added by fiso installer\n%s\n' "$line" >>"$rc"
    echo "Added $dir to PATH in $rc. Open a new terminal, then run: fiso"
    exit 0
    ;;
esac
echo "Run: fiso"
