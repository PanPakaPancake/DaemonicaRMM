# ADR-0019: Zero-Cost Signierung und macOS Zurückstellung

- Status: Strategie Accepted; SignPath-Eignung offen.

## Entscheidung
Windows: öffentlich vertrauenswürdige Authenticode-Signierung angestrebt; kostenlose SignPath Foundation Bewerbung nach öffentlichem Repository/Release, aber Zulassung und RMM-Funktionsumfang schriftlich klären. Keine bezahlte Signing-Abhängigkeit im Zero-Cost-Basismodell. Bei Ablehnung unsigned/checksum/Provenance transparent oder Releaseweg neu entscheiden.

macOS Agent ist zurückgestellt bis kostenlose Notarisierung/Signierung oder Finanzierung verfügbar. Apple-Developer-Program-Kosten nicht als Pflicht einplanen.

## Konsequenzen
- SignPath-Bedingungen und „No hacking tools“-Klausel prüfen.
- Funktionen nicht verschleiern oder aufteilen, um Eligibility zu umgehen.
- Publisher/Trust-Anzeige transparent dokumentieren.
