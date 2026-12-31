#!/bin/sh
# Offline installer for Tuna @VERSION@. All files come from this extracted ZIP.
set -eu
umask 077

fail() { printf 'Tuna: %s\n' "$*" >&2; exit 1; }
[ "$#" -eq 0 ] || fail 'Use TUNA_INSTALL_DIR to choose a different directory.'
case "$0" in
    /*) here=$0 ;;
    *)  here=$PWD/$0 ;;
esac
base=$(CDPATH='' cd -P "${here%/*}" && pwd -P)
case "$(uname -s)/$(uname -m)" in
    Linux/x86_64|Linux/amd64) target=linux-amd64; expected=@LINUX_AMD64@ ;;
    Linux/aarch64|Linux/arm64) target=linux-arm64; expected=@LINUX_ARM64@ ;;
    Darwin/x86_64|Darwin/arm64)
        mac_version=$(SYSTEM_VERSION_COMPAT=0 sw_vers -productVersion)
        [ "${mac_version%%.*}" -ge 13 ] || fail 'Tuna requires macOS 13 or later.'
        target=darwin-universal; expected=@DARWIN_UNIVERSAL@ ;;
    *) fail 'Supported hosts are Linux x86-64/ARM64 and macOS 13+ Intel/Apple Silicon.' ;;
esac
src="$base/bin/$target/tuna"
[ -f "$src" ] && [ ! -L "$src" ] || fail 'Extract the entire ZIP into a new folder first.'
case "${TUNA_INSTALL_DIR:-}" in
    '') dest=${HOME:?Set HOME or TUNA_INSTALL_DIR}/@UNIX_DIR@ ;;
    *)  dest=$TUNA_INSTALL_DIR ;;
esac
case "$dest" in /*) ;; *) fail 'TUNA_INSTALL_DIR must be an absolute path.' ;; esac

digest() {
    if command -v sha256sum >/dev/null 2>&1; then
        line=$(sha256sum < "$1") || return 1
    elif command -v shasum >/dev/null 2>&1; then
        line=$(shasum -a 256 < "$1") || return 1
    else
        fail 'Install sha256sum or shasum to verify the binary.'
    fi
    [ "${line%% *}" = "$expected" ]
}

digest "$src" || fail 'SHA-256 mismatch. Download a fresh copy.'
out="$dest/tuna"
if [ -e "$out" ] || [ -L "$out" ]; then
    [ ! -L "$out" ] && [ -f "$out" ] && [ -x "$out" ] && digest "$out" ||
        fail "Keeping existing $out. Choose another TUNA_INSTALL_DIR."
else
    mkdir -p "$dest"
    stage=$(mktemp -d "$dest/.tuna-install.XXXXXXXX")
    trap 'rm -f "$stage/tuna"; rmdir "$stage"' EXIT
    trap 'exit 1' HUP INT TERM
    cp "$src" "$stage/tuna"
    digest "$stage/tuna" || fail 'Could not verify the installed copy.'
    chmod 0755 "$stage/tuna"
    # Same filesystem, no replacement if another installer wins the race.
    ln "$stage/tuna" "$dest/" || fail "Cannot create $out. Check for an existing file or choose a local disk with hard links."
fi
printf 'Tuna @VERSION@ (@SHORT@) installed at %s\n' "$out"
if [ "$(command -v tuna || :)" = "$out" ]; then
    printf '%s\n' 'Try: tuna version'
else
    printf 'Add this folder to PATH: %s\n' "$dest"
    printf '%s\n' 'See INSTALL.txt for the command to use in this terminal.'
fi
