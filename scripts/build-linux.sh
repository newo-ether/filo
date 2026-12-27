#!/bin/sh
# Builds the two self-contained binaries from one clean revision. Does not publish.
set -eu
umask 022
[ "$#" -eq 1 ] || { echo 'Usage: sh scripts/build-linux.sh NEW_OUTPUT_DIRECTORY' >&2; exit 2; }
output=$(realpath -m -- "$1")
cd -- "$(dirname -- "$0")/.."
revision=$(git rev-parse --verify HEAD)
ancestors=$(git rev-list --max-count=256 --skip=1 HEAD | tr '\n' ' ')
[ -z "$(git status --porcelain --untracked-files=all)" ] || { echo 'Build from a clean checkout.' >&2; exit 1; }
# Go can omit VCS metadata in linked worktrees (.git is a file). Build the
# exact commit in a private checkout. Ignored files and output directories
# in the developer's checkout can never influence the second architecture.
stage=$(mktemp -d)
cleanup() { [ -d "$stage" ] && rm -rf -- "$stage"; }
trap cleanup EXIT
trap 'exit 1' HUP INT TERM
git clone --quiet --no-hardlinks --no-checkout -- . "$stage/source"
cd "$stage/source"
git checkout --quiet --detach "$revision"
mkdir -p -- "$(dirname -- "$output")"
mkdir -- "$output"
export CGO_ENABLED=0 GOOS=linux
go mod verify
for cpu in amd64 arm64; do
    file=filo-linux-$cpu
    GOARCH=$cpu go build -mod=readonly -buildvcs=true -trimpath -ldflags="-s -w -X 'github.com/newo-ether/filo/internal/linuxinstall.releaseAncestors=$ancestors'" -o "$output/$file" ./cmd/filo
    go version -m "$output/$file" | grep -Fq "vcs.revision=$revision"
    go version -m "$output/$file" | grep -Fq 'vcs.modified=false'
done
cp install.sh LICENSE THIRD_PARTY_NOTICES.txt "$output/"
cd -- "$output"
chmod 755 install.sh filo-linux-amd64 filo-linux-arm64
sha256sum filo-linux-amd64 filo-linux-arm64 install.sh LICENSE THIRD_PARTY_NOTICES.txt > checksums-linux.txt
sha256sum -c checksums-linux.txt
printf 'Filo revision %s\n' "$revision"
