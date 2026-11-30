# ADR-0005: React SPA und UI-Stack

- Status: Accepted

## Entscheidung
React + TypeScript + Vite als SPA; shadcn/ui mit Base UI und Tailwind CSS v4; TanStack Router; TanStack Query für Server State; Zustand für lokalen UI-State; React Hook Form + Zod.

## Konsequenzen
- UI-Bibliothek ist Ausgangspunkt, kein unverändertes Standarddesign.
- eigenes DaemonicaRMM Design System.
- keine externen Fonts/CDNs/Analytics.
- API Clients und Typen werden aus API Contracts generiert, soweit geeignet.
