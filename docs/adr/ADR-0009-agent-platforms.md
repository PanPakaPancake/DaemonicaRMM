# ADR-0009: Agent-Plattformstrategie

- Status: Accepted

## Entscheidung
Windows ist die erste Plattform: Rust-Service + getrennte Tauri-2-GUI. x64 vollständig, ARM64 früh nativ, x86 nicht geplant; Server Core ohne GUI. Linux folgt früh in 1.x als Headless-Service + CLI für Ubuntu LTS/Debian Stable, x86_64 und ARM64. macOS ist aufgrund Zero-Cost/Notarisierung zurückgestellt; geplantes Design: LaunchDaemon + Tauri Companion.

## Konsequenzen
- Capabilities statt vorgetäuschter Feature-Parität.
- native Provider je OS.
- lokale Benutzeroberfläche erhält keine SYSTEM-Rechte.
- Plattform-Lifecycle vor Release prüfen.
