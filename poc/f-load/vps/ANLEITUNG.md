# Kapazitätsmessung auf dem VPS – Schritt für Schritt

Diese Anleitung gehört zu PoC J (`poc/f-load`, README Abschnitt 9). Sie misst, wie viel CPU, RAM und Platte der Normalbetrieb mit 2.500 bis 20.000 simulierten Geräten auf einer echten Linux-VM braucht.

**Dauer:** etwa 45–60 Minuten für den Standardlauf (vier Größen), mit `--mit-lastspitzen` etwa 15 Minuten mehr.
**Voraussetzungen:** x86_64-VPS mit Ubuntu 26.04 LTS (empfohlen), 24.04/22.04 oder Debian 12, root-Zugang per SSH, mindestens 15 GB freier Platz. Am besten ein frischer VPS, auf dem sonst nichts läuft.

## Was das Skript auf dem VPS verändert

- Es installiert **PostgreSQL 16** per `apt` (ohne den Standard-Datenbankcluster), dieselbe Version wie beim ersten Messlauf. Ubuntu 26.04 bringt selbst nur PostgreSQL 18 mit; dann bindet das Skript das offizielle Paketarchiv `apt.postgresql.org` ein, das 26.04 unterstützt.
  - Wenn du kein fremdes Paketarchiv möchtest: `./messung.sh --pg-version 18` nimmt das PostgreSQL aus Ubuntu 26.04. Die Zahlen sind dann nicht ganz 1:1 mit dem ersten Lauf vergleichbar.
- Es legt den Ordner `/var/lib/daemonica-capacity` an: eigene Testdatenbank, nur auf `127.0.0.1:55432`, mit einem zufälligen Passwort, das nirgends angezeigt wird.
- Es hebt **nur für den Testprozess** das Limit für offene Dateien an. Systemeinstellungen (sysctl, Firewall, Dienste) werden nicht geändert.
- Es öffnet **keine Ports nach außen** und sendet keine Daten an Dritte.

## Schritt 1 – Paket herunterladen (auf deinem Windows-PC)

1. Öffne im Browser die Seite des Workflows **poc-j-vps-paket** im Repository (Reiter *Actions*), klicke auf den neuesten grünen Lauf.
2. Lade unten unter *Artifacts* die Datei **daemonica-kapazitaet-linux-amd64** herunter. Du bekommst eine ZIP-Datei, z. B. in `Downloads`.
3. Entpacke die ZIP-Datei. Darin liegt `daemonica-kapazitaet-linux-amd64.tar.gz`.

## Schritt 2 – Paket auf den VPS kopieren (PowerShell auf dem PC)

Ersetze `IP-DES-VPS` durch die Adresse aus dem Hostinger-Panel:

```powershell
cd $HOME\Downloads\daemonica-kapazitaet-linux-amd64
scp .\daemonica-kapazitaet-linux-amd64.tar.gz root@IP-DES-VPS:/root/
```

## Schritt 3 – Anmelden und Messung starten (SSH)

```powershell
ssh root@IP-DES-VPS
```

Auf dem VPS:

```bash
cd /root
tar -xzf daemonica-kapazitaet-linux-amd64.tar.gz
cd daemonica-kapazitaet-linux-amd64
apt-get install -y tmux            # falls noch nicht vorhanden
tmux new -s messung                # Messung läuft weiter, auch wenn SSH abbricht
./messung.sh
```

- Wenn die SSH-Verbindung abbricht: neu anmelden und `tmux attach -t messung` eingeben.
- Varianten:
  - `./messung.sh --geraete 10000` misst nur eine Größe (ca. 15 Minuten).
  - `./messung.sh --mit-lastspitzen` misst zusätzlich Befehlsschub und Wiederverbindungs-Sturm mit 10.000 Geräten.
- Während der Messung bitte nichts anderes auf dem VPS laufen lassen. Das verfälscht die CPU-Werte.

## Schritt 4 – Ergebnis zurückgeben

Am Ende zeigt das Skript die Ergebnistabelle an und nennt einen Ordner `results-<Datum>`. Zwei Dateien brauche ich:

- `results-<Datum>/report.md` (Ergebnistabelle)
- `results-<Datum>/system.txt` (Eckdaten der Maschine, ohne Hostname oder IP)

Am einfachsten: beide mit `cat` anzeigen und den Text in den Chat kopieren:

```bash
cat results-*/system.txt results-*/report.md
```

Oder das ganze Archiv auf den PC holen (PowerShell auf dem PC) und im Chat hochladen:

```powershell
scp root@IP-DES-VPS:/root/daemonica-kapazitaet-linux-amd64/results-*.tar.gz .
```

Die Dateien enthalten keine Passwörter (das Datenbank-Passwort wird in allen Protokollen durch `***` ersetzt).

## Schritt 5 – Aufräumen

```bash
./messung.sh --aufraeumen
```

Das stoppt die Testdatenbank und löscht `/var/lib/daemonica-capacity`. PostgreSQL selbst bleibt installiert; entfernen mit `apt-get purge 'postgresql-16*' postgresql-common`. Wenn der VPS nur für den Test gemietet ist, kannst du ihn danach einfach kündigen bzw. neu aufsetzen.

## Wenn etwas schiefgeht

| Meldung | Bedeutung / Abhilfe |
| --- | --- |
| `Bitte als root starten` | `sudo ./messung.sh` |
| `Auf diesem Rechner läuft bereits ein PostgreSQL` | Ein vorhandenes PostgreSQL würde die Messung verfälschen. `systemctl stop postgresql` und neu starten. |
| `Prüfsummen stimmen nicht` | Datei beim Kopieren beschädigt. Neu herunterladen und kopieren. |
| `Zu wenig freier Plattenplatz` | Mindestens 15 GB frei machen. |
| Test endet mit `FAIL` | Bitte die Datei `results-<Datum>/kapazitaet.log` schicken (enthält keine Passwörter). |
