#!/bin/sh
# Installs nerdr-mobile, the connector of nerdr's mobile app, from its
# GitHub releases, on the Linux or macOS machine nerdr runs on:
#
#   curl -fsSL https://nerdr.app/install-mobile.sh | sh
#
# With --relay it installs nerdr-relay too, the push gateway for those who
# run their own (see relay/README.md); it is not needed to use the app:
#
#   curl -fsSL https://nerdr.app/install-mobile.sh | sh -s -- --relay
#
# NERDR_MOBILE_VERSION=v0.1.0 picks a release instead of the latest, and
# NERDR_MOBILE_INSTALL_DIR a folder instead of ~/.local/bin, one of the
# folders the app looks in over SSH.
set -eu

REPO="nerdr-dev/nerdr-mobile"
INSTALL_DIR="${NERDR_MOBILE_INSTALL_DIR:-$HOME/.local/bin}"
VERSION="${NERDR_MOBILE_VERSION:-latest}"

main() {
    relay=""
    for a in "$@"; do
        case "$a" in
            --relay) relay=1 ;;
            *)       err "unknown option $a; the only one is --relay" ;;
        esac
    done

    case "$(uname -s)" in
        Linux)  os="linux" ;;
        Darwin) os="darwin" ;;
        *)      err "nerdr-mobile runs on Linux and macOS, not $(uname -s)" ;;
    esac
    case "$(uname -m)" in
        x86_64|amd64)  arch="amd64" ;;
        aarch64|arm64) arch="arm64" ;;
        *)             err "no nerdr-mobile build for $(uname -m)" ;;
    esac

    need curl
    need tar
    if command -v sha256sum >/dev/null 2>&1; then
        sha256() { sha256sum "$1" | awk '{ print $1 }'; }
    elif command -v shasum >/dev/null 2>&1; then
        sha256() { shasum -a 256 "$1" | awk '{ print $1 }'; }
    else
        err "needs sha256sum or shasum to check the download"
    fi

    if [ "$VERSION" = "latest" ]; then
        base="https://github.com/${REPO}/releases/latest/download"
    else
        base="https://github.com/${REPO}/releases/download/${VERSION}"
    fi

    tmp="$(mktemp -d)"
    trap 'rm -rf "$tmp"' EXIT

    fetch "${base}/checksums.txt" "${tmp}/checksums.txt"
    install_one nerdr-mobile
    log "installed $("${INSTALL_DIR}/nerdr-mobile" version) to ${INSTALL_DIR}/nerdr-mobile"
    if [ -n "$relay" ]; then
        install_one nerdr-relay
        log "installed nerdr-relay to ${INSTALL_DIR}/nerdr-relay"
        log "a running relay goes on with the old one until it is restarted"
    fi

    command -v nerdr >/dev/null 2>&1 || [ -x "$HOME/.local/bin/nerdr" ] ||
        warn "nerdr is not installed; get it first: curl -fsSL https://nerdr.app/install.sh | sh"
    log "now add this machine in the app: https://github.com/${REPO}#set-up"
}

# install_one downloads the archive of the program $1 for this machine,
# checks it against checksums.txt, and puts the program in INSTALL_DIR.
install_one() {
    archive="$1-${os}-${arch}.tar.gz"
    log "downloading ${archive} (${VERSION})"
    fetch "${base}/${archive}" "${tmp}/${archive}"

    want="$(awk -v f="$archive" '$2 == f { print $1 }' "${tmp}/checksums.txt")"
    [ -n "$want" ] || err "checksums.txt has no entry for ${archive}"
    [ "$(sha256 "${tmp}/${archive}")" = "$want" ] || err "checksum of ${archive} does not match"

    tar -xzf "${tmp}/${archive}" -C "$tmp" "$1"
    mkdir -p "$INSTALL_DIR"
    # Move, not copy, so a running program keeps its old binary.
    mv "${tmp}/$1" "${INSTALL_DIR}/$1"
    chmod +x "${INSTALL_DIR}/$1"
}

fetch() {
    curl -fsSL --retry 3 --connect-timeout 10 "$1" -o "$2" || err "could not download $1"
}

log()  { printf '  \033[32m>\033[0m %s\n' "$1"; }
warn() { printf '  \033[33m!\033[0m %s\n' "$1"; }
err()  { printf '  \033[31mx\033[0m %s\n' "$1" >&2; exit 1; }

need() {
    command -v "$1" >/dev/null 2>&1 || err "needs $1; install it, or download nerdr-mobile from https://github.com/${REPO}/releases"
}

main "$@"
