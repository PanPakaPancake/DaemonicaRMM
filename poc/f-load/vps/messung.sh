#!/usr/bin/env bash
# DaemonicaRMM – PoC J: Kapazitätsmessung auf einer echten Linux-VM (VPS).
#
# Aufruf als root im entpackten Paketordner:
#   ./messung.sh                     # Standard: 2.500, 5.000, 10.000, 20.000 Geräte
#   ./messung.sh --geraete 10000     # nur eine Größe
#   ./messung.sh --mit-lastspitzen   # zusätzlich Befehlsschub + Wiederverbindungs-Sturm (10.000)
#   ./messung.sh --pg-version 18     # anderes PostgreSQL (Standard 16 wie im Container-Lauf)
#   ./messung.sh --aufraeumen        # Testdatenbank und Arbeitsordner wieder entfernen
#
# Was das Skript tut:
#   1. Systemdaten sammeln (CPU, RAM, Platte, Kernel) – ohne Hostnamen oder IP-Adressen.
#   2. PostgreSQL 16 installieren, falls nicht vorhanden (Ubuntu-/Debian-Paket, sonst das
#      offizielle PostgreSQL-Paketarchiv apt.postgresql.org). Kein Standard-Cluster.
#   3. Einen eigenen, nur lokal erreichbaren PostgreSQL-Cluster (127.0.0.1:55432) mit
#      zufälligem Passwort anlegen. Das Passwort verlässt die Maschine nicht.
#   4. Die vorgebauten Testprogramme ausführen und die Ergebnisse in einen Ordner
#      results-<Datum> schreiben (plus .tar.gz).
#
# Nichts wird nach außen geöffnet: Datenbank, Gateway und Simulator lauschen nur auf
# 127.0.0.1. Es werden keine Daten an Dritte gesendet. Externe Verbindungen gibt es nur
# für apt (Paketquellen des Systems bzw. apt.postgresql.org).
set -euo pipefail

WORK=/var/lib/daemonica-capacity
PGVER=16
PGPORT=55432
DEVICES="2500,5000,10000,20000"
WINDOW="5m"
WARMUP="60s"
SPIKES=0
CLEANUP=0
HERE="$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)"

say()  { printf '\n\033[1;36m==> %s\033[0m\n' "$*"; }
warn() { printf '\033[1;33m!!  %s\033[0m\n' "$*" >&2; }
die()  { printf '\033[1;31mFEHLER: %s\033[0m\n' "$*" >&2; exit 1; }

while [ $# -gt 0 ]; do
  case "$1" in
    --geraete)          DEVICES="${2:?Zahl fehlt}"; shift 2 ;;
    --fenster)          WINDOW="${2:?Dauer fehlt}"; shift 2 ;;
    --mit-lastspitzen)  SPIKES=1; shift ;;
    --pg-version)       PGVER="${2:?Version fehlt}"; shift 2 ;;
    --aufraeumen)       CLEANUP=1; shift ;;
    -h|--help)          sed -n '2,21p' "$0"; exit 0 ;;
    *) die "Unbekannte Option: $1 (Hilfe: ./messung.sh --help)" ;;
  esac
done
[[ "$DEVICES" =~ ^[0-9]+(,[0-9]+)*$ ]] || die "--geraete erwartet Zahlen mit Komma, z. B. 5000,10000"
[[ "$WINDOW" =~ ^[0-9]+[smh]$ ]] || die "--fenster erwartet z. B. 5m"
[[ "$PGVER" =~ ^1[6-9]$ ]] || die "--pg-version erwartet 16 bis 19"
PGBIN=/usr/lib/postgresql/$PGVER/bin

[ "$(id -u)" = 0 ] || die "Bitte als root starten (sudo ./messung.sh)."
[ "$(uname -m)" = x86_64 ] || die "Das Paket ist für x86_64 gebaut, dieser Rechner ist $(uname -m)."

stop_cluster() {
  if [ -f "$WORK/pgdata/postmaster.pid" ]; then
    local v; v="$(cat "$WORK/pgdata/PG_VERSION" 2>/dev/null || echo "$PGVER")"
    runuser -u postgres -- "/usr/lib/postgresql/$v/bin/pg_ctl" -D "$WORK/pgdata" -m fast stop >/dev/null || true
  fi
}

if [ "$CLEANUP" = 1 ]; then
  say "Räume auf"
  [ -f "$WORK/pgdata/PG_VERSION" ] && PGVER="$(cat "$WORK/pgdata/PG_VERSION")"
  stop_cluster
  rm -rf "$WORK"
  echo "Arbeitsordner $WORK entfernt. PostgreSQL-Pakete bleiben installiert;"
  echo "entfernen mit: apt-get purge 'postgresql-$PGVER*' postgresql-common"
  exit 0
fi

for f in bin/f-load.test bin/loadsim f-load/migrations c-job-queue/bootstrap/00_roles.sql c-job-queue/migrations c-e2e/migrations; do
  [ -e "$HERE/$f" ] || die "Paket unvollständig: $f fehlt. Bitte das ganze Archiv entpacken."
done
if [ -f "$HERE/SHA256SUMS" ]; then
  say "Prüfe Prüfsummen des Pakets"
  (cd "$HERE" && sha256sum --quiet -c SHA256SUMS) || die "Prüfsummen stimmen nicht. Paket neu herunterladen."
fi

# --- 1. Systemdaten ----------------------------------------------------------
STAMP="$(date -u +%Y%m%d-%H%M%S)"
OUT="$HERE/results-$STAMP"
mkdir -p "$OUT"
say "Sammle Systemdaten nach $OUT/system.txt"
CORES="$(nproc)"
MEM_KB="$(awk '/MemTotal/ {print $2}' /proc/meminfo)"
MEM_GB=$(( MEM_KB / 1024 / 1024 ))
{
  echo "Zeitpunkt (UTC): $(date -u '+%Y-%m-%d %H:%M:%S')"
  echo "Betriebssystem: $(. /etc/os-release && echo "$PRETTY_NAME")"
  echo "Kernel: $(uname -r)"
  echo "Virtualisierung: $(systemd-detect-virt 2>/dev/null || echo unbekannt)"
  echo "CPU-Kerne (nproc): $CORES"
  lscpu | grep -E '^(Model name|Thread\(s\) per core|Core\(s\) per socket|Socket\(s\)|CPU MHz|Hypervisor vendor|L3 cache)' || true
  echo "RAM: $(free -h | awk '/Mem:/ {print $2}') (MemTotal ${MEM_KB} kB)"
  echo "Swap: $(free -h | awk '/Swap:/ {print $2}')"
  echo "Platte für $WORK: $(df -h --output=size,avail,fstype "$(dirname "$WORK")" | tail -1)"
  lsblk -d -o NAME,SIZE,ROTA,TYPE 2>/dev/null | grep -v loop || true
  echo "Lastdurchschnitt vor dem Test: $(cut -d' ' -f1-3 /proc/loadavg)"
  echo "Limit offene Dateien (Shell): $(ulimit -n), fs.nr_open: $(cat /proc/sys/fs/nr_open)"
  echo "Lokaler Portbereich: $(cat /proc/sys/net/ipv4/ip_local_port_range | tr '\t' ' ')"
  echo "Steal-Zeit seit Boot (Jiffies, Hinweis auf geteilte CPU): $(awk '/^cpu / {print $9}' /proc/stat)"
} > "$OUT/system.txt"
cat "$OUT/system.txt"

if [ "$CORES" -lt 4 ] || [ "$MEM_GB" -lt 14 ]; then
  warn "Kleiner als die Referenz-VM (4 Kerne / 16 GB). Die Messung läuft trotzdem; die Ergebnisse werden entsprechend eingeordnet."
fi

AVAIL_GB=$(( $(df --output=avail -k "$(dirname "$WORK")" | tail -1) / 1024 / 1024 ))
[ "$AVAIL_GB" -ge 15 ] || die "Zu wenig freier Plattenplatz (${AVAIL_GB} GB, mindestens 15 GB nötig)."

if pgrep -x postgres >/dev/null && ! [ -f "$WORK/pgdata/postmaster.pid" ]; then
  die "Auf diesem Rechner läuft bereits ein PostgreSQL. Die Messung zählt die CPU aller postgres-Prozesse und wäre verfälscht. Bitte vorher stoppen (z. B. systemctl stop postgresql)."
fi

# --- 2. PostgreSQL ----------------------------------------------------------
if [ ! -x "$PGBIN/initdb" ]; then
  say "Installiere PostgreSQL $PGVER (ohne Standard-Cluster)"
  export DEBIAN_FRONTEND=noninteractive
  apt-get update -q
  apt-get install -y -q postgresql-common
  sed -i 's/^#\?\s*create_main_cluster.*/create_main_cluster = false/' /etc/postgresql-common/createcluster.conf
  # Ubuntu 26.04 liefert PostgreSQL 18; 16 kommt dann aus apt.postgresql.org (unterstützt 26.04).
  if ! apt-cache show "postgresql-$PGVER" >/dev/null 2>&1; then
    say "postgresql-$PGVER nicht in den Systemquellen; binde apt.postgresql.org ein"
    /usr/share/postgresql-common/pgdg/apt.postgresql.org.sh -y
  fi
  apt-get install -y -q "postgresql-$PGVER"
fi
"$PGBIN/postgres" --version | tee -a "$OUT/system.txt"

# --- 3. Eigener Cluster ------------------------------------------------------
stop_cluster
rm -rf "$WORK"
install -d -o postgres -g postgres -m 0700 "$WORK" "$WORK/run"
PW="$(head -c 24 /dev/urandom | od -An -tx1 | tr -d ' \n')"
[[ "$PW" =~ ^[0-9a-f]{48}$ ]] || die "Zufallspasswort konnte nicht erzeugt werden."
PWFILE="$WORK/pw"
( umask 077; printf '%s\n' "$PW" > "$PWFILE" ); chown postgres:postgres "$PWFILE"
say "Lege PostgreSQL-Cluster in $WORK/pgdata an (nur 127.0.0.1:$PGPORT)"
runuser -u postgres -- "$PGBIN/initdb" -D "$WORK/pgdata" -U postgres --auth=scram-sha-256 \
  --pwfile="$PWFILE" -E UTF8 --locale=C.UTF-8 >/dev/null
rm -f "$PWFILE"

# Konfiguration wie im Container-Lauf (16 GB). Bei weniger RAM anteilig: 25 % / 75 %.
if [ "$MEM_GB" -ge 15 ]; then SB="4GB"; ECS="12GB"; else SB="$(( MEM_KB / 4 / 1024 ))MB"; ECS="$(( MEM_KB * 3 / 4 / 1024 ))MB"; fi
cat >> "$WORK/pgdata/postgresql.conf" <<EOF

# --- DaemonicaRMM Kapazitätsmessung ---
listen_addresses = '127.0.0.1'
port = $PGPORT
unix_socket_directories = '$WORK/run'
max_connections = 100
shared_buffers = $SB
effective_cache_size = $ECS
work_mem = 16MB
maintenance_work_mem = 512MB
max_wal_size = 8GB
random_page_cost = 1.1
synchronous_commit = on
EOF
cp "$WORK/pgdata/postgresql.conf" "$OUT/postgresql.conf"
runuser -u postgres -- "$PGBIN/pg_ctl" -D "$WORK/pgdata" -l "$WORK/postgres.log" -w start >/dev/null
trap 'stop_cluster' EXIT

# --- 4. Messung --------------------------------------------------------------
# Viele gleichzeitige Verbindungen brauchen viele Dateideskriptoren (Befund PoC J).
if ! ulimit -n 1048576 2>/dev/null && ! ulimit -n "$(cat /proc/sys/fs/nr_open)" 2>/dev/null; then
  ulimit -n "$(ulimit -Hn)"
  warn "Limit für offene Dateien nur auf $(ulimit -n) anhebbar (Container?). Größen darüber scheitern beim Verbinden."
fi
echo "Limit offene Dateien für den Test: $(ulimit -n)" | tee -a "$OUT/system.txt"

# Testprogramme brauchen Lesezugriff als Benutzer postgres (für /proc-Speicherwerte
# der PostgreSQL-Prozesse). Kopie in den Arbeitsordner.
install -d -o postgres -g postgres "$WORK/bundle"
cp -r "$HERE/bin" "$HERE/f-load" "$HERE/c-job-queue" "$HERE/c-e2e" "$WORK/bundle/"
chown -R postgres:postgres "$WORK/bundle"
# Der Paketordner (z. B. unter /root) ist für postgres nicht lesbar: Bericht erst im
# Arbeitsordner schreiben, danach kopieren.
REPORT="$WORK/report.md"
install -o postgres -g postgres -m 0644 /dev/null "$REPORT"

run_test() { # $1 = Name, $2 = Regex, $3 = Timeout, Rest = Umgebungsvariablen
  local name="$1" re="$2" to="$3"; shift 3
  say "Starte $name (Ausgabe auch in $OUT/$name.log)"
  # setpriv behält das angehobene Limit für offene Dateien (runuser/su setzen es per PAM zurück).
  ( cd "$WORK/bundle/f-load" && env -i PATH=/usr/bin:/bin HOME="$WORK" TMPDIR="$WORK" \
      POC_ADMIN_URL="postgres://postgres:${PW}@127.0.0.1:${PGPORT}/postgres?sslmode=disable" \
      POC_LOADSIM_BIN="$WORK/bundle/bin/loadsim" POC_LOAD_REPORT="$REPORT" "$@" \
      setpriv --reuid=postgres --regid=postgres --init-groups \
      "$WORK/bundle/bin/f-load.test" -test.v -test.count=1 -test.timeout="$to" -test.run "$re" ) \
    2>&1 | sed "s/${PW}/***/g" | tee "$OUT/$name.log"
  return "${PIPESTATUS[0]}"
}

RC=0
run_test kapazitaet 'TestCapacity|TestCompactTelemetryIsolation' 240m \
  POC_CAP_DEVICES="$DEVICES" POC_CAP_WINDOW="$WINDOW" POC_CAP_WARMUP="$WARMUP" || RC=$?

if [ "$SPIKES" = 1 ]; then
  run_test lastspitzen 'TestAgentLoad' 60m POC_LOAD_AGENTS=10000 POC_LOAD_TENANTS=50 \
    POC_LOAD_HEARTBEAT=30s POC_LOAD_POLL=60s POC_LOAD_IDLE=30s || RC=$?
fi

{
  echo "Lastdurchschnitt nach dem Test: $(cut -d' ' -f1-3 /proc/loadavg)"
  echo "Steal-Zeit nach dem Test (Jiffies): $(awk '/^cpu / {print $9}' /proc/stat)"
} >> "$OUT/system.txt"
sed "s/${PW}/***/g" "$WORK/postgres.log" > "$OUT/postgres.log" 2>/dev/null || true
cp "$REPORT" "$OUT/report.md"
tar -czf "$OUT.tar.gz" -C "$HERE" "$(basename "$OUT")"

say "Fertig (Exit-Code $RC). Ergebnisse:"
echo "  $OUT/report.md      <- Ergebnistabelle"
echo "  $OUT/system.txt     <- Eckdaten der Maschine"
echo "  $OUT.tar.gz  <- alles zusammen"
echo
cat "$OUT/report.md"
exit "$RC"
