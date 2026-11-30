# Versionierung und Kompatibilität

## 1. Produkt-/Komponentenversionen

Koordiniertes Produktrelease mit unabhängigen Komponentenversionen. Beispielhafte Struktur, keine echten Versionszusagen:

- Backend
- Webportal
- Windows Agent
- Agent GUI
- Agent Protocol
- Plugin SDK
- Datenbankschema/Migrationsstand

Jedes Produktrelease enthält ein signiertes Manifest mit Komponenten, Versionen, Mindest-/Maximal-Kompatibilität, Migrationen, Features und bekannten Einschränkungen.

## 2. Semantic Versioning

`MAJOR.MINOR.PATCH` je veröffentlichter Komponente. Protokolle und Plugin-SDK besitzen eigene kompatibilitätsbewusste Versionierung.

## 3. Agent-Kompatibilität

Backend unterstützt standardmäßig aktuelle Agent-Major-Version plus mindestens die zwei vorherigen Minor-Versionen, sofern Protokollkompatibilität besteht. Sicherheitskritische Mindestversionen können angehoben werden. Inkompatible Agenten werden kontrolliert abgewiesen.

## 4. Releasekanäle

Vorgesehen: Development, Beta/Preview und Stable. Release-Artefakte sind reproduzierbar bzw. nachvollziehbar, signiert (sofern Signing-Eligibility besteht), mit SHA-256, SBOM, Provenance und Kompatibilitätsmanifest.

## 5. Migrationskompatibilität

- Goose-Migrationen versioniert.
- veröffentlichte Migrationen nicht nachträglich ändern.
- expand/contract für Breaking Changes, wo sinnvoll.
- keine destruktiven Migrationen ohne explizite Freigabe und Recoveryplan.
- Rollback nicht pauschal sicher annehmen; bei Datenverlustgefahr Forward-Fix.
