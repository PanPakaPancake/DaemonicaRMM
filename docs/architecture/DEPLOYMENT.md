# Deployment und Infrastruktur

## 1. Standarddeployment

- Ubuntu-VM als Host.
- Docker Compose.
- Ein Host für initiale Installation.
- lokale persistente Volumes/Verzeichnisse.
- Reverse Proxy und TLS.
- PostgreSQL im selben Deployment (externe PostgreSQL-Instanz kann später optional werden).
- Agent Gateway, Backend, Frontend, Relay und Migrationsjob als klar definierte Dienste.
- Container minimal, non-root wo möglich, capabilities reduziert, read-only rootfs wo möglich.
- keine Docker-Socket-Mounts in Anwendungscontainern.
- Secrets nicht in Image oder Git.

## 2. Keine Pflichtkomponenten

- kein Kubernetes
- keine HA-/Clusterlösung in 1.0
- kein Redis
- kein RabbitMQ/NATS
- kein MinIO/S3
- keine externe Telemetrie-/Monitoring-Cloud
- keine externe Hersteller-Relay-Infrastruktur

## 3. Domain / DNS

Beispielnamen (Platzhalter, keine bereits bestätigte Domain):
- `rmm.example.invalid`
- `api.example.invalid`
- `relay.example.invalid`
- `docs.example.invalid`

Endgültige Namen werden durch den Betreiber festgelegt. DNS und TLS müssen klar dokumentiert sein.

## 4. Egress

Standardmäßig Default-Deny für ausgehende externe Verbindungen aus Produktdiensten. Erlaubte Ziele werden explizit pro Integration dokumentiert und aktiviert. Beispiele: Let's Encrypt ACME, M365 Graph, SMTP-Server, freigegebene CVE-/Security-Feeds, GitHub Release/Updatequellen. Deaktivierte Integration darf keine Hintergrundverbindung aufbauen.

Host-OS-Paketupdates sind von Produktcontainern getrennt und können vom Betreiber unabhängig zugelassen werden.

## 5. Sicherer Betrieb

- Nicht-root-Prozesse soweit möglich.
- getrennte Docker-Netze.
- minimale Ports.
- Health Checks und Restart Policies.
- Ressourcenlimits und Log-Rotation.
- Backups erfolgen initial über VM-/Host-Backup-Software; PostgreSQL-Konsistenz muss nachgewiesen werden.
- frischer Installations- und Wiederherstellungstest ist Release-Abnahmekriterium.

## 6. Skalierung

10.000 Agents erfordern Lasttests. Spätere Auslagerung von Relay/Gateway/DB ist möglich. Compose auf einem Host ist keine Cluster-Orchestrierung. Keine HA-Zusage.
