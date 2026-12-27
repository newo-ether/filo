#!/bin/sh
# Exercise the actual bootstrap and release binary in an isolated home.
# Only the HTTP client is a fixture. No service or host account is changed.
set -eu
umask 077
[ "$#" = 1 ] && [ "$(id -u)" != 0 ] || { echo 'Use a non-root account and one Linux output directory.' >&2; exit 1; }
release=$(CDPATH='' cd -- "$1" && pwd -P)
d=$(mktemp -d)
trap 'rm -rf -- "$d"' EXIT
trap 'exit 1' HUP INT TERM
cd "$d"
HOME="$d/home with spaces"
mkdir "$HOME" "$d/bin" "$d/release"
export HOME
case "$(uname -m)" in
    aarch64|arm64) asset=filo-linux-arm64 ;;
    *) asset=filo-linux-amd64 ;;
esac
cp "$release/$asset" "$release/checksums-linux.txt" "$d/release/"
cp "$release/install.sh" .
export FIXTURE="$d/release" PATH="$d/bin:$PATH"
cat > bin/curl <<'CURL'
#!/bin/sh
set -eu
out=
if [ -n "${OFFLINE_SENTINEL-}" ]; then : > "$OFFLINE_SENTINEL"; exit 98; fi
while [ "$#" -gt 0 ]; do
    case "$1" in
        -o) out=$2; shift ;;
        https://*) url=$1 ;;
    esac
    shift
done
case "$url" in
    https://github.com/newo-ether/filo/releases/latest)
        printf 'https://github.com/newo-ether/filo/releases/tag/v9.8.7' ;;
    https://github.com/newo-ether/filo/releases/download/v9.8.7/*)
        case "${FAULT-}" in
            foreign) printf '302 https://github.com.invalid/external' ;;
            loop) printf '307 %s' "$url" ;;
            downgrade) printf '302 http://github.com/file' ;;
            unavailable) exit 22 ;;
            *) printf '302 https://release-assets.githubusercontent.com/fixture/%s' "${url##*/}" ;;
        esac ;;
    https://release-assets.githubusercontent.com/fixture/*)
        cp -- "$FIXTURE/${url##*/}" "$out"
        printf '200 ' ;;
    *) exit 99 ;;
esac
CURL
chmod 700 bin/curl
reject() {
    if sh ./install.sh identity "$@" > result 2>&1; then echo 'Accepted bad release' >&2; exit 1; fi
    grep -q '^Filo:' result
}
unset FILO_VERSION FAULT
base=$(sh install.sh identity --offline "$FIXTURE")
printf '%s' "$base" | grep -q '"product":"Filo"'
export OFFLINE_SENTINEL="$d/network-attempt"
ln -s "$FIXTURE" "$d/release with spaces"
[ "$base" = "$(sh install.sh identity --json --offline "$d/release with spaces")" ]
[ "$base" = "$(sh -s -- "--offline=$FIXTURE" identity --json < install.sh)" ]
reject --json --offline
reject --offline ""
reject --offline "$FIXTURE" --json --offline "$FIXTURE"
reject --json --offline=
reject --json --offline --json
[ ! -e "$OFFLINE_SENTINEL" ] || { echo 'Offline mode attempted a download' >&2; exit 1; }
unset OFFLINE_SENTINEL
[ "$base" = "$(sh -s -- identity < install.sh)" ]
[ "$base" = "$(FILO_VERSION=v9.8.7 sh install.sh identity)" ]
FILO_VERSION='v1.2.3/extra' reject
for FAULT in foreign loop downgrade unavailable; do
    export FAULT
    reject
done
unset FAULT
printf x >> "$FIXTURE/$asset"
reject
reject --offline "$FIXTURE"
cp "$release/$asset" "$FIXTURE/"
cat "$release/checksums-linux.txt" >> "$FIXTURE/checksums-linux.txt"
reject
reject --offline "$FIXTURE"
cp "$release/checksums-linux.txt" "$FIXTURE/"
rm -- "$FIXTURE/$asset"
ln -s -- "$release/$asset" "$FIXTURE/$asset"
reject --offline "$FIXTURE"
[ -z "$(find "$HOME" -name '.filo-setup.*' -print -quit)" ]
echo 'Verified local and simulated release bootstrap, bad checksums, redirects and cleanup.'
