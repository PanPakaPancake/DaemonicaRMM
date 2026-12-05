#!/usr/bin/env bash
# Baut das VPS-Paket für die Kapazitätsmessung (PoC J). Braucht Go; läuft in GitHub
# Actions (Workflow poc-j-vps-paket) oder lokal. Ergebnis: dist/daemonica-kapazitaet-linux-amd64.tar.gz
set -euo pipefail
cd "$(dirname "${BASH_SOURCE[0]}")/.."        # poc/f-load
POC="$(cd .. && pwd)"
NAME=daemonica-kapazitaet-linux-amd64
DIST="$PWD/vps/dist"
STAGE="$DIST/$NAME"
rm -rf "$DIST"
mkdir -p "$STAGE/bin" "$STAGE/f-load" "$STAGE/c-job-queue" "$STAGE/c-e2e"

export CGO_ENABLED=0 GOOS=linux GOARCH=amd64
go test -c -trimpath -o "$STAGE/bin/f-load.test" .
go build -trimpath -o "$STAGE/bin/loadsim" ./cmd/loadsim

cp -r migrations "$STAGE/f-load/"
cp -r "$POC/c-job-queue/migrations" "$POC/c-job-queue/bootstrap" "$STAGE/c-job-queue/"
cp -r "$POC/c-e2e/migrations" "$STAGE/c-e2e/"
cp vps/messung.sh vps/ANLEITUNG.md "$STAGE/"
cp "$POC/../LICENSE" "$STAGE/LICENSE"
{
  echo "Quelle: github.com/PanPakaPancake/DaemonicaRMM, Commit ${GITHUB_SHA:-$(git rev-parse HEAD 2>/dev/null || echo unbekannt)}"
  echo "Gebaut: $(date -u '+%Y-%m-%d %H:%M:%S') UTC mit $(go version)"
} > "$STAGE/BUILDINFO.txt"
(cd "$STAGE" && find . -type f ! -name SHA256SUMS -print0 | sort -z | xargs -0 sha256sum > SHA256SUMS)
tar -czf "$DIST/$NAME.tar.gz" -C "$DIST" "$NAME"
sha256sum "$DIST/$NAME.tar.gz" | tee "$DIST/$NAME.tar.gz.sha256"
