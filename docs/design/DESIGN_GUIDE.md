# DaemonicaRMM – Visual Design Guide

**Status:** verbindliche visuelle Leitlinie  
**Designrichtung:** Kombination aus „Elegant & Modern“ (Variante 2) und „Minimalistisch / Technisch“ (Variante 3)  
**Maskottchen:** dezent  
**Neon-Effekte:** mittel  
**Primäres Theme:** Dark  
**Produkt:** DaemonicaRMM – self-hosted MSP Remote Monitoring & Management

> Dieser Leitfaden ist die verbindliche visuelle Referenz für Webportal, Kundenportal, Login, Onboarding, Windows-Agent-Oberflächen und spätere Client-Oberflächen. Er beschreibt die Designrichtung und Gestaltungsregeln, nicht die endgültige technische Implementierung einzelner Screens.

## 1. Verbindliche Designentscheidung

DaemonicaRMM kombiniert die hochwertige, moderne Anmutung von **Designvariante 2 – Elegant & Modern** mit der Informationsdichte und Zurückhaltung von **Designvariante 3 – Minimalistisch / Technisch**.

Die Oberfläche soll:

- professionell und vertrauenswürdig wie ein Enterprise-MSP-Produkt wirken;
- technisch, präzise und effizient sein;
- die Markenfarben Magenta, Violett und Cyan erkennbar einsetzen;
- überwiegend dunkle, ruhige Oberflächen verwenden;
- mittlere, gezielte Neon- und Glow-Effekte einsetzen;
- auch bei umfangreichen Tabellen, Sensoren und technischen Daten gut lesbar bleiben.

**Nicht das Ziel:** eine Gaming-Oberfläche, ein überladenes Cyberpunk-Theme oder eine dauerhaft animierte Neon-Inszenierung. Die Markenidentität darf auffallen, die Arbeitsoberfläche muss im täglichen Betrieb ruhig und produktiv bleiben.

## 2. Markenreferenzen und Assets

Die folgenden Bilddateien sind die visuellen Quellen für die Umsetzung:

- `assets/daemonica-brand-reference.png` – vom Projektinhaber bereitgestellte Logo- und Maskottchenreferenz. Sie ist die maßgebliche Referenz für Charakter, Logoform, Farbwirkung und Markencharakter.
- `assets/design-direction-reference.png` – ausgewähltes Konzeptboard mit den Richtungen Elegant & Modern und Minimalistisch / Technisch. Es dient als Layout- und Stilreferenz, nicht als pixelgenaue Spezifikation.

### Regeln für Logo und Maskottchen

1. Das bereitgestellte Logo darf nicht gestreckt, verzerrt, gespiegelt oder eigenmächtig umgestaltet werden.
2. Die Charaktermerkmale des Maskottchens (Gesicht, Haare, Hörner, Flügel, Farbgebung und Ausdruck) sind konsistent zu halten.
3. Das Maskottchen wird **dezent** eingesetzt: bevorzugt bei Login, Erst-Onboarding, Hilfebereichen, leeren Zuständen und ausgewählten Erfolgsmeldungen.
4. In dicht belegten Arbeitsansichten – z. B. Geräteinventar, Monitoringtabellen, Patchübersichten, Auditlogs und Netzwerkdetails – ist das Maskottchen grundsätzlich nicht präsent.
5. Das Maskottchen darf keine kritischen Informationen, Bedienelemente, Tabellen oder Diagramme überlagern.
6. Keine neuen Charaktervarianten, Posen, Emotes oder alternativen Logos erfinden, ohne dass diese als Marken-Asset ausdrücklich freigegeben wurden.
7. Für produktive UI-Nutzung sollen separate, optimierte Assets bereitgestellt werden: vollständiges Logo/Wordmark, kompaktes Markenzeichen, Maskottchenmotiv und Favicon/App-Icon. Das zusammengesetzte Referenzbild nicht automatisch aggressiv zuschneiden oder als Ersatz für alle Asset-Varianten verwenden.
8. Seitenverhältnis und freie Fläche der jeweiligen Assets erhalten. Keine Verzerrung.

Die Konzeptgrafik kann Beispieltexte, Zahlen oder UI-Details enthalten, die nur illustrativ sind. Diese sind keine fachlichen Produktanforderungen und dürfen nicht als echte Daten oder verbindliche Funktionsdefinition übernommen werden.

## 3. Farbpalette und Design Tokens

Die Werte unten sind der Startpunkt für ein zentrales Theme. Sie sind an der bereitgestellten Marke und dem ausgewählten Mockup ausgerichtet. Vor Release müssen Kontrastwerte in den tatsächlich verwendeten Komponenten geprüft werden.

### 3.1 Grundfarben

| Token | Startwert | Verwendung |
|---|---|---|
| `--dr-bg` | `#080812` | Primärer App-Hintergrund |
| `--dr-bg-deep` | `#05050B` | Login-/Splash-Hintergrund, selten |
| `--dr-surface` | `#11111F` | Standardkarten und Panels |
| `--dr-surface-raised` | `#19182A` | Erhöhte Panels, Dropdowns, Popovers |
| `--dr-surface-hover` | `#211D33` | Hover-/selektierte Flächen |
| `--dr-border` | `#302840` | Dezente Trennlinien und Rahmen |
| `--dr-border-strong` | `#55416E` | Hervorgehobene Rahmen und Fokusumrandungen |
| `--dr-text` | `#F5F2FA` | Primärer Text |
| `--dr-text-secondary` | `#B9B2C7` | Sekundärer Text |
| `--dr-text-muted` | `#91879F` | Zurückhaltende Metadaten; nicht für wichtige Informationen auf dunklem Grund ohne Kontrastprüfung |

### 3.2 Markenfarben

| Token | Startwert | Verwendung |
|---|---|---|
| `--dr-magenta` | `#F01090` | Primärer Markenakzent, aktive Navigation, primäre Aktionen |
| `--dr-violet` | `#A65FF7` | Sekundärer Markenakzent, Diagrammserien, Hervorhebungen |
| `--dr-cyan` | `#00E6F2` | Technische Akzente, Links, Fokus-/Interaktionsdetails und ausgewählte Datenserien |
| `--dr-brand-gradient` | `linear-gradient(110deg, #F01090 0%, #A65FF7 55%, #00DDEB 100%)` | Sparsam für Markenmomente, ausgewählte primäre Aktionen oder Login-Elemente |

### 3.3 Semantische Statusfarben

Statusfarben dienen der fachlichen Bedeutung und sind nicht mit Markenfarben gleichzusetzen.

| Token | Startwert | Bedeutung |
|---|---|---|
| `--dr-success` | `#22C55E` | Erfolgreich, gesund, verifiziert |
| `--dr-warning` | `#F59E0B` | Warnung, Aufmerksamkeit erforderlich |
| `--dr-danger` | `#F04458` | Kritisch, fehlgeschlagen, Sicherheitsrisiko |
| `--dr-info` | `#38BDF8` | Neutrale Information |

Status niemals ausschließlich über Farbe vermitteln. Immer zusätzlich Text, Symbol oder einen anderen eindeutigen Hinweis verwenden.

### 3.4 Glow-Effekte

Neon-Effekte haben mittlere Intensität und sind kontextbezogen:

- Glow bevorzugt bei Fokus, Hover, aktiver Navigation, ausgewählten primären Aktionen und sehr wichtigen Statusmarkierungen.
- Standardkarten, Tabellenzeilen und Eingabefelder haben keinen dauerhaften starken Glow.
- Keine flächendeckenden Neonränder um alle Komponenten.
- Glow darf Textkontrast, Lesbarkeit oder Fokus-Erkennbarkeit nicht verschlechtern.
- Animationen und pulsierende Effekte nur bei zeitkritischen Zuständen und nicht dauerhaft.

Beispielwerte als Startpunkt:

```css
:root {
  --dr-glow-magenta: 0 0 14px rgb(240 16 144 / 18%);
  --dr-glow-cyan: 0 0 14px rgb(0 230 242 / 15%);
  --dr-glow-violet: 0 0 14px rgb(166 95 247 / 16%);
}
```

## 4. Typografie

- Bevorzugt eine moderne, gut lesbare Sans-Serif-Schrift.
- Geeignete Startreihenfolge: lokal gebündelte, lizenzgeprüfte Schrift wie Inter; Fallback auf `Segoe UI`, `system-ui`, sans-serif.
- Monospace-Schrift für Code, Logs, IP-Adressen, IDs, Hashes und technische Kennungen: `ui-monospace`, `SFMono-Regular`, `Consolas`, monospace.
- Keine extern geladenen Webfonts oder Google-Fonts-CDNs.
- Schriftdateien, sofern gebündelt, müssen lokal ausgeliefert und lizenzrechtlich dokumentiert werden.
- Zahlen in Monitoring, Inventar und Metriken nach Möglichkeit mit tabellarischen Ziffern darstellen.
- Überschriften klar hierarchisieren; keine übergroßen Marketing-Überschriften in technischen Arbeitsansichten.

## 5. Layout, Navigation und Informationsdichte

### 5.1 App-Shell

- Desktop-first, da die primären Nutzer MSP-Techniker und Administratoren sind.
- Linke Seitenleiste für Hauptnavigation, mit kompakter und optional erweiterbarer Darstellung.
- Obere Leiste für globale Suche, Mandanten-/Kundenkontext, Benachrichtigungen und Benutzerkonto.
- Hauptinhalt auf einer klaren, konsistenten Rasterstruktur.
- Breadcrumbs und eindeutige Seitentitel bei tiefen Navigationshierarchien.
- Keine großflächigen dekorativen Header in datenintensiven Ansichten.

### 5.2 Spacing und Geometrie

4-px-Basiseinheit. Empfohlene Abstände: 4, 8, 12, 16, 20, 24, 32, 40 und 48 px.

| Token | Startwert |
|---|---:|
| `--dr-radius-sm` | `6px` |
| `--dr-radius-md` | `10px` |
| `--dr-radius-lg` | `14px` |
| `--dr-radius-xl` | `18px` |

- Abgerundete Ecken, aber keine übermäßig pillenförmigen Panels.
- Konsistente Höhe von Eingabefeldern und Buttons.
- Visuelle Gruppierung durch Abstände und subtile Flächenunterschiede statt durch starke Rahmen.
- Tabellen dürfen kompakt sein; Nutzer müssen eine gut lesbare Standarddichte und – wo sinnvoll – eine kompakte Dichte wählen können.

### 5.3 Datenreiche technische Ansichten

Für Geräteinventar, Monitoring, Patchmanagement, Vulnerability Management, Auditlogs und Netzwerkmanagement gilt Variante 3 als maßgebliche Referenz:

- Hohe Informationsdichte bei klarer visueller Hierarchie.
- Filter, Suche, Sortierung und Spaltenauswahl gut auffindbar.
- Tabellenköpfe bei langen Listen optional fixiert.
- Wichtige Zustände und Aktionen direkt erkennbar.
- Details vorzugsweise in Detailseiten, Seitenpanels oder klar strukturierten Tabs statt in überladenen Karten.
- Keine dekorativen Diagramme ohne operationalen Mehrwert.
- Lade-, Leer-, Fehler- und Berechtigungszustände immer gestalten.

## 6. Komponentenregeln

### Buttons

- Primäraktion: Magenta oder zurückhaltender Markenverlauf, klarer Text und eindeutiger Fokuszustand.
- Sekundäraktion: neutrale dunkle Fläche mit dezenter Umrandung.
- Destruktive Aktionen: semantische Danger-Farbe, niemals nur Magenta.
- Einheitliche Größen, Abstände und Disabled-Zustände.
- Keine reine Icon-Schaltfläche ohne zugänglichen Namen bzw. Tooltip.

### Formulare

- Klare Labels außerhalb des Placeholder-Textes.
- Hilfetexte und Validierungsfehler unmittelbar am Feld.
- Tastaturbedienbarkeit und sichtbarer Fokus.
- Secrets standardmäßig maskieren; Reveal-Aktion explizit.
- Keine kritischen Sicherheitsoptionen durch Farbe oder unklare Toggles verschleiern.

### Tabellen

- Ruhige Oberflächen, subtile Zeilentrennung und gut sichtbare Hover-/Selektionszustände.
- Status mit Text und Icon ergänzen.
- Sortierung, Filterzustand und Pagination klar anzeigen.
- Bulk-Aktionen deutlich von Einzelaktionen trennen.
- Bei destruktiven Bulk-Aktionen Umfang und betroffene Geräte explizit bestätigen.

### Dialoge und Seitenpanels

- Für kurze, fokussierte Aufgaben verwenden.
- Komplexe Konfigurationen gehören auf eigene Seiten oder in mehrstufige Wizards.
- Kritische Aktionen zeigen Folgen, Zielobjekte und erforderliche Bestätigung.
- Dialoge müssen per Tastatur bedienbar sein und Fokus korrekt verwalten.

### Diagramme und Datenvisualisierung

- Dunkle, unaufdringliche Diagrammflächen.
- Cyan, Magenta und Violett als Marken-/Datenserien sparsam einsetzen.
- Semantische Statusfarben nicht für beliebige Datenserien zweckentfremden.
- Achsen, Einheiten, Zeiträume und Legenden eindeutig beschriften.
- Keine Information allein durch Farbe vermitteln.
- Diagramme müssen auch ohne Glow und Animation verständlich bleiben.

## 7. Produktspezifische Gestaltungsregeln

### MSP-Dashboard

- Professioneller Überblick über Geräte, Verfügbarkeit, kritische Alarme, Patch- und Sicherheitsstatus.
- Kennzahlen klar priorisieren; keine künstlich überladenen KPI-Karten.
- Maskottchen nicht dauerhaft im Dashboard platzieren. Falls verwendet, klein und in einem begrenzten Willkommens- oder Hilfebereich.

### Techniker- und Admin-Oberflächen

- Informationsdichte und Arbeitsgeschwindigkeit haben Vorrang.
- Schnelle Suche, Filter, Tastaturbedienung und klare Aktionspfade.
- Technische Details und Fehlermeldungen präzise und kopierbar darstellen.
- Remote-Control-, Skript- und Sicherheitsaktionen müssen klar erkennbar und visuell eindeutig sein.

### Kundenportal

- Gleiche Markenidentität, aber vereinfachte Navigation und reduzierte technische Detailtiefe.
- Nur die vom MSP freigegebenen Informationen anzeigen.
- Keine Admin-Funktionen oder Remote-Control-Aktionen standardmäßig sichtbar machen.

### Login und Onboarding

- Hier darf die Markenidentität stärker wirken.
- Logo prominent, Maskottchen dezent als unterstützendes Markenelement.
- Login-Formular bleibt klar und barrierearm.
- Sicherheits- und Einrichtungsinformationen nicht hinter dekorativen Elementen verstecken.

### Windows-Agent

- Eigenständige, reduzierte Oberfläche und Tray-Icon im selben visuellen System.
- Kleine Statusansicht für Verbindungszustand, letzte Synchronisierung und freigegebene Benutzeraktionen.
- Keine permanente Animation, kein aufdringliches Maskottchen.
- Agent-Oberfläche darf keine administrativen Funktionen offenlegen, die nicht explizit vorgesehen und autorisiert sind.

## 8. Barrierefreiheit und Bedienbarkeit

Ziel ist WCAG 2.2 AA für die Weboberflächen.

- Kontraste für Text, Icons, Grenzen und Fokusindikatoren überprüfen.
- Vollständige Tastaturbedienbarkeit.
- Sichtbare Fokusindikatoren; nicht ausschließlich über Glow darstellen.
- Semantische HTML-Elemente und zugängliche Namen für interaktive Komponenten.
- Screenreader-freundliche Tabellen, Dialoge und Statusmeldungen.
- `prefers-reduced-motion` berücksichtigen.
- Animationen kurz, funktional und abschaltbar halten.
- Farbe nie als einziges Bedeutungssignal verwenden.
- Bei kleinen Viewports keine kritischen Aktionen oder Statusinformationen verstecken.

## 9. Performance, Datenschutz und Self-Hosting

- Keine externen CDNs, Tracking-Skripte, Analytics-Dienste oder externen Schriftquellen.
- Logos, Icons, Fonts und UI-Ressourcen lokal ausliefern.
- Keine Ressourcen von Drittservern nachladen, wenn die Funktion nicht ausdrücklich als externe Integration aktiviert wurde.
- Animationen und dekorative Effekte ressourcenschonend implementieren.
- Große Tabellen und Ereignislisten performant rendern; bei Bedarf Virtualisierung einsetzen.
- UI darf keine Secrets oder vertraulichen Werte unbeabsichtigt in DOM, Logs oder Fehlermeldungen offenlegen.

## 10. Design Tokens und Implementierungsregeln

1. Alle Farben, Abstände, Radien, Schatten, Schriftgrößen und Bewegungsparameter zentral als Design Tokens definieren.
2. Komponenten verwenden Tokens statt willkürlicher Inline-Farbwerte.
3. Kein einzelnes Modul darf sein eigenes, abweichendes Farbsystem erfinden.
4. UI-Komponenten nach Möglichkeit aus einem gemeinsamen Design-System beziehen.
5. Farben und Komponenten müssen vor Verwendung auf Kontrast und Barrierefreiheit geprüft werden.
6. Bei einer Abweichung von diesem Guide muss der Grund dokumentiert werden; keine stillschweigende Designabweichung.
7. Neue Module müssen die bestehende visuelle Sprache übernehmen und ihre Screens in die gemeinsame Komponentenbibliothek integrieren.
8. Die Design Tokens frameworkunabhängig dokumentieren; die konkrete technische Umsetzung (z. B. CSS Custom Properties oder Theme-Konfiguration) im Frontend-Architekturentscheid festlegen.

## 11. Visuelle Qualitätssicherung

UI-Änderungen sind nicht allein anhand eines erfolgreichen Builds abgeschlossen.

Für relevante UI-Komponenten und Screens:

- Komponenten- und Interaktionstests ergänzen.
- Responsive Darstellung mindestens für breite Desktop-, Laptop-/Tablet- und schmale Mobilansichten prüfen.
- Tastaturbedienung und Fokusführung prüfen.
- Kontrast und Statusdarstellung prüfen.
- Lade-, Fehler-, Leer- und Berechtigungszustände visuell prüfen.
- Bei größeren UI-Änderungen visuelle Regressionstests oder Screenshot-Vergleiche ergänzen.
- Keine Tests, Linter, Accessibility-Prüfungen oder Security Gates entfernen bzw. abschwächen, nur um einen grünen Build zu erzielen.

## 12. Arbeitsanweisung für Claude Code

Vor jeder Frontend- oder Agent-UI-Implementierung ist dieser Leitfaden zu lesen und anzuwenden.

Claude Code muss:

1. die gewählte Richtung **Elegant & Modern + Minimalistisch / Technisch** beibehalten;
2. das Dark Theme mit mittleren, gezielten Neon-Akzenten als Standard verwenden;
3. das Maskottchen dezent und nur in passenden Kontexten einsetzen;
4. die zentralen Design Tokens und gemeinsamen Komponenten verwenden;
5. keine externen Fonts, CDNs, Tracking- oder Analytics-Ressourcen einführen;
6. keine Markenassets eigenmächtig verändern oder neue Maskottchenvarianten erfinden;
7. neue UI-Komponenten barrierearm, responsiv und testbar implementieren;
8. bei unklaren Designentscheidungen zunächst bestehende Komponenten und diesen Leitfaden heranziehen, statt einen neuen Stil zu erfinden;
9. erforderliche Abweichungen begründen und dokumentieren;
10. visuelle Änderungen zusammen mit den relevanten Tests und Qualitätsprüfungen liefern.

### Empfohlener Verweis in `CLAUDE.md`

```markdown
## UI and Branding Requirements

Before implementing or modifying any user interface, read and follow
Dieser Leitfaden ist die verbindliche visuelle Referenz für alle UI-Arbeiten.

The approved visual direction is **Elegant & Modern + Minimalistisch / Technisch**,
with a dark default theme, medium and restrained neon accents, and subtle mascot
usage. The supplied brand reference assets are authoritative. Do not invent,
redesign, distort, or replace brand assets without approval.

Use the shared design tokens and components. Do not introduce external CDNs,
remote fonts, tracking, or analytics. UI work must meet the project's accessibility,
responsive-design, testing, and security quality gates.
```

---

**Leitprinzip:** DaemonicaRMM soll unverwechselbar nach seiner Marke aussehen, sich aber wie ein ausgereiftes, professionelles MSP-Produkt bedienen lassen. Die Technik steht im Vordergrund; Neon und Maskottchen unterstützen die Identität, ohne die Arbeit zu stören.
