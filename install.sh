#!/bin/sh
# Filo Linux per-user bootstrap. Safe with "curl ... | sh": all questions
# are read directly from the controlling terminal by the verified executable.
set -eu
umask 077
die() { printf 'Filo: %s\n' "$*" >&2; exit 1; }

main() {
    [ "$(uname -s)" = Linux ] || die "This installer requires Linux."
    [ "$(id -u)" != 0 ] || die "Run setup from your normal user account without sudo."
    case "$(uname -m)" in
        x86_64|amd64) arch=amd64 ;;
        aarch64|arm64) arch=arm64 ;;
        *) die "Supported processors are x86-64 and ARM64." ;;
    esac
    asset=filo-linux-$arch
    action=install
    case "${1-}" in
        install|upgrade|status|uninstall|list-clients|start|stop|restart|pair|identity) action=$1; shift ;;
    esac
    src=
    if [ "${1-}" = --offline ]; then
        [ "$#" -ge 2 ] || die "Missing release directory."
        src=$(CDPATH='' cd -- "$2" && pwd -P) || die "Invalid release directory."
        shift 2
    fi
    case "${HOME-}" in /*) ;; *) die "No absolute home directory." ;; esac
    work=$(mktemp -d "$HOME/.filo-setup.XXXXXXXXXX")
    trap 'rm -f -- "$work/$asset" "$work/checksums-linux.txt"; rmdir -- "$work"' EXIT
    trap 'exit 130' INT
    trap 'exit 143' TERM HUP
    if [ -z "$src" ]; then
        command -v curl >/dev/null || die "curl is required for online installation."
        repo=https://github.com/newo-ether/filo/releases
        version=${FILO_VERSION-}
        if [ -z "$version" ]; then
            target=$(curl -q -fsS --proto '=https' --retry 2 --connect-timeout 12 --max-time 30 \
                -o /dev/null -w '%{redirect_url}' "$repo/latest")
            case "$target" in "$repo"/tag/*) version=${target##*/} ;; *) die "No published Filo version found." ;; esac
        fi
        case "$version" in *[!0-9.v]*) die "Invalid Filo version." ;; esac
        printf '%s\n' "$version" | grep -Eq '^v[0-9]+\.[0-9]+\.[0-9]+$' || die "Invalid Filo version."
        for name in checksums-linux.txt "$asset"; do
            max=65536
            [ "$name" != "$asset" ] || max=134217728
            url="$repo/download/$version/$name"
            # Follow each asset redirect explicitly. Never forward credentials
            # or let a release location choose an arbitrary host or protocol.
            i=0
            while :; do
                i=$((i+1))
                [ "$i" -le 6 ] || die "Too many release redirects."
                case "$url" in
                    https://github.com/*|https://release-assets.githubusercontent.com/*|https://objects.githubusercontent.com/*) ;;
                    *) die "Unexpected release location." ;;
                esac
                location=$(curl -q -fsS --retry 2 --proto '=https' --connect-timeout 12 --max-time 240 \
                    --max-filesize "$max" -o "$work/$name" -w '%{http_code} %{redirect_url}' "$url") ||
                    die "Could not fetch $name for $version. The current installation was left untouched."
                case "$location" in
                    '200 '*) break ;;
                    30[12378]' '*) url=${location#* } ;;
                    *) die "Unexpected release response." ;;
                esac
            done
        done
    else
        for name in checksums-linux.txt "$asset"; do
            [ -f "$src/$name" ] && [ ! -L "$src/$name" ] || die "Missing release file $name."
            cp -- "$src/$name" "$work/$name"
        done
    fi
    cd -- "$work"
    [ "$(wc -c < checksums-linux.txt)" -le 65536 ] && [ "$(wc -c < "$asset")" -le 134217728 ] ||
        die "Release asset exceeds size limit."
    hash=$(awk -v file="$asset" '$2==file || $2=="*"file { n++; if(NF!=2 || length($1)!=64 || $1~/[^a-f0-9A-F]/) bad=1; h=$1 }
        END {if (bad || n!=1) exit 1; print tolower(h)}' checksums-linux.txt) || die "Missing or ambiguous Linux checksum."
    printf '%s  %s\n' "$hash" "$asset" | sha256sum --check --status - || die "Linux binary checksum mismatch."
    chmod 700 "$asset"
    "./$asset" "$action" "$@"
}
main "$@"
