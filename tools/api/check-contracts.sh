#!/usr/bin/env bash
# Prüft die API-Verträge (REST: api/openapi.yaml, Agent: proto/) und weist
# inkompatible Änderungen gegenüber einem Basis-Commit zurück.
#
# Aufruf aus dem Repository-Wurzelverzeichnis:
#   tools/api/check-contracts.sh <basis-commit>
# Benötigt im PATH: vacuum, oasdiff, buf, git. Läuft ohne Netzwerkzugriff.
#
# Ablauf:
#   1. Selbsttest: Eine absichtlich inkompatible Kopie beider Verträge MUSS
#      erkannt werden. Sonst ist die Prüfung wirkungslos und schlägt fehl.
#   2. Lint beider Verträge (vacuum mit api/vacuum-ruleset.yaml, buf lint).
#   3. Breaking-Change-Prüfung gegen den Basis-Commit (oasdiff, buf breaking).
#      Existiert ein Vertrag im Basis-Commit noch nicht, wird das gemeldet.
set -euo pipefail

base="${1:?Basis-Commit fehlt (z. B. origin/main)}"
work="$(mktemp -d)"
trap 'rm -rf "$work"' EXIT

fail() { echo "FEHLER: $*" >&2; exit 1; }

echo "== Selbsttest: inkompatible Änderungen werden erkannt"
# REST: Pfad /version entfernen.
sed '/^  \/version:$/,/^components:$/{/^components:$/!d}' api/openapi.yaml >"$work/openapi-broken.yaml"
cmp -s api/openapi.yaml "$work/openapi-broken.yaml" && fail "Selbsttest konnte openapi.yaml nicht verändern"
if oasdiff breaking api/openapi.yaml "$work/openapi-broken.yaml" --fail-on ERR >/dev/null; then
  fail "oasdiff hat das Entfernen eines Pfads nicht erkannt"
fi
# Protobuf: Feldnummer ändern.
mkdir -p "$work/proto-broken"
cp -r proto/. "$work/proto-broken/"
sed -i 's/int64 sent_unix_ms = 1;/int64 sent_unix_ms = 99;/' "$work/proto-broken/daemonica/agent/v1/agent.proto"
cmp -s proto/daemonica/agent/v1/agent.proto "$work/proto-broken/daemonica/agent/v1/agent.proto" \
  && fail "Selbsttest konnte agent.proto nicht verändern"
if buf breaking "$work/proto-broken" --against proto >/dev/null 2>&1; then
  fail "buf breaking hat eine geänderte Feldnummer nicht erkannt"
fi
echo "Selbsttest bestanden."

echo "== Lint: OpenAPI (vacuum)"
vacuum lint --no-banner --no-style --details --ruleset api/vacuum-ruleset.yaml --ignore-file api/vacuum-ignore.yaml api/openapi.yaml

echo "== Lint: Protobuf (buf)"
buf lint proto
buf format --diff --exit-code proto

echo "== Kompatibilität gegenüber $base"
if git cat-file -e "$base:api/openapi.yaml" 2>/dev/null; then
  git show "$base:api/openapi.yaml" >"$work/openapi-base.yaml"
  oasdiff breaking "$work/openapi-base.yaml" api/openapi.yaml --fail-on ERR
  echo "OpenAPI: keine inkompatible Änderung."
else
  echo "OpenAPI: im Basis-Commit noch nicht vorhanden, nichts zu vergleichen."
fi
if git cat-file -e "$base:proto/buf.yaml" 2>/dev/null; then
  buf breaking proto --against ".git#ref=$(git rev-parse "$base"),subdir=proto"
  echo "Protobuf: keine inkompatible Änderung."
else
  echo "Protobuf: im Basis-Commit noch nicht vorhanden, nichts zu vergleichen."
fi
