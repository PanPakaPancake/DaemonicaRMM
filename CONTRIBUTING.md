# Beiträge zu DaemonicaRMM

Danke für dein Interesse. Bitte lies vor einem Beitrag `CLAUDE.md` (verbindliche Projektregeln), `docs/security/SECURITY_GATES.md` und für UI-Arbeit `docs/design/DESIGN_GUIDE.md`.

## Lizenz und Developer Certificate of Origin (DCO)

DaemonicaRMM steht unter **AGPL-3.0-only**. Mit einem Beitrag stellst du deinen Code unter dieselbe Lizenz. Eine CLA (Contributor License Agreement) gibt es nicht (Entscheidung D-08).

Jeder Commit aus einem Fork braucht eine Zeile nach dem [Developer Certificate of Origin 1.1](https://developercertificate.org/):

```
Signed-off-by: Vorname Nachname <mail@example.org>
```

Name und E-Mail müssen zum Commit-Autor passen. `git commit -s` fügt die Zeile automatisch ein. Die CI prüft das für jeden PR aus einem Fork.

## Ablauf

1. Für größere Änderungen zuerst ein Issue eröffnen und den Ansatz abstimmen.
2. Kleine, abgegrenzte PRs. Tests gehören in denselben PR (Unit-, Integrations- und Negativtests passend zur Änderung).
3. Neue Abhängigkeiten nur nach Lizenz- und Kostenprüfung (`CLAUDE.md` Abschnitt 9) und mit Eintrag in `docs/release/DEPENDENCY_REVIEW.md`.
4. Keine Geheimnisse, keine echten Kunden- oder Zugangsdaten, auch nicht in Tests.
5. Die CI muss grün sein. Prüfungen werden nie abgeschwächt, um einen Build grün zu bekommen.

## Sicherheitslücken

Bitte nicht als öffentliches Issue melden, sondern wie in `SECURITY.md` beschrieben.
