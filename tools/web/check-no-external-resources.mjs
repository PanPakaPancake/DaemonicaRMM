#!/usr/bin/env node
// Prüft den fertigen Web-Build auf extern geladene Ressourcen (CDNs, Fonts,
// Tracking). CLAUDE.md Abschnitt 6: alles wird lokal ausgeliefert.
// Aufruf: node tools/web/check-no-external-resources.mjs <dist-ordner>
import { readdirSync, readFileSync, statSync } from "node:fs";
import { extname, join } from "node:path";
import { fileURLToPath } from "node:url";

// Muster für Stellen, an denen ein Browser eine Ressource nachlädt.
const PATTERNS = [
  /<(?:script|link|img|iframe|source|video|audio)\b[^>]*\b(?:src|href)\s*=\s*["']?(?:https?:)?\/\//gi,
  /@import\s+(?:url\()?["']?(?:https?:)?\/\//gi,
  /url\(\s*["']?(?:https?:)?\/\//gi,
];

export function findExternal(text) {
  const hits = [];
  for (const re of PATTERNS) {
    for (const m of text.matchAll(re)) hits.push(m[0]);
  }
  return hits;
}

function* files(dir) {
  for (const n of readdirSync(dir)) {
    const p = join(dir, n);
    if (statSync(p).isDirectory()) yield* files(p);
    else yield p;
  }
}

if (process.argv[1] === fileURLToPath(import.meta.url)) {
  const dir = process.argv[2];
  if (!dir) {
    console.error("Aufruf: check-no-external-resources.mjs <dist-ordner>");
    process.exit(2);
  }
  const problems = [];
  for (const f of files(dir)) {
    if (![".html", ".css"].includes(extname(f))) continue;
    for (const hit of findExternal(readFileSync(f, "utf8")))
      problems.push(`${f}: ${hit}`);
  }
  if (problems.length > 0) {
    console.error("Externe Ressourcen gefunden:");
    for (const p of problems) console.error("  - " + p);
    process.exit(1);
  }
  console.log("Keine externen Ressourcen im Build.");
}
