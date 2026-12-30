#!/usr/bin/env bash
set -euo pipefail

ROOT="$(cd "$(dirname "$0")/.." && pwd)"
cd "$ROOT"

echo "==> gofmt check"
UNFORMATTED=$(gofmt -l .)
if [ -n "$UNFORMATTED" ]; then
  echo "ERROR: unformatted Go files:"
  echo "$UNFORMATTED"
  exit 1
fi

echo "==> anti-slop marker check (TODO/FIXME/HACK)"
if grep -rnE "//[[:space:]]*(TODO|FIXME|HACK)" --include='*.go' .; then
  echo "ERROR: unresolved TODO/FIXME/HACK markers found"
  exit 1
fi

echo "==> go vet (CGO_ENABLED=0)"
CGO_ENABLED=0 go vet ./...

echo "==> go test -race"
go test -count=1 -race ./...

echo "==> go build (CGO_ENABLED=0) & size budget (< 20MB)"
TMP_BIN="$(mktemp /tmp/onedrop-gate-XXXXXX)"
trap 'rm -f "$TMP_BIN"' EXIT
CGO_ENABLED=0 go build -ldflags="-s -w" -o "$TMP_BIN" .
SIZE_BYTES=$(stat -f%z "$TMP_BIN")
SIZE_MB=$((SIZE_BYTES / 1024 / 1024))
echo "Binary size: ${SIZE_BYTES} bytes (${SIZE_MB} MB)"
if [ "$SIZE_BYTES" -gt 20971520 ]; then
  echo "ERROR: binary exceeds 20MB budget (${SIZE_BYTES} bytes)"
  exit 1
fi

echo "ALL GATES PASSED"
