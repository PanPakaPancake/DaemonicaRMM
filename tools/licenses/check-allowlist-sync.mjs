#!/usr/bin/env node
// Prüft, dass die Lizenzliste in agent/deny.toml mit
// tools/licenses/allowlist.json übereinstimmt (plus AGPL-3.0-only für eigene
// Crates). So kann die Liste nicht an einer Stelle still erweitert werden.
import { readFileSync } from "node:fs";
import { dirname, join } from "node:path";
import { fileURLToPath } from "node:url";

export function denyAllowList(toml) {
  const m = toml.match(/^\[licenses\][\s\S]*?^allow\s*=\s*\[([\s\S]*?)^\]/m);
  if (!m) throw new Error("[licenses] allow = [...] nicht gefunden");
  return [...m[1].matchAll(/"([^"]+)"/g)].map((x) => x[1]).sort();
}

if (process.argv[1] === fileURLToPath(import.meta.url)) {
  const root = join(dirname(fileURLToPath(import.meta.url)), "..", "..");
  const allow = JSON.parse(
    readFileSync(join(root, "tools/licenses/allowlist.json"), "utf8"),
  ).allowed;
  const expected = [...allow, "AGPL-3.0-only"].sort();
  const actual = denyAllowList(
    readFileSync(join(root, "agent/deny.toml"), "utf8"),
  );
  if (JSON.stringify(expected) !== JSON.stringify(actual)) {
    console.error(
      "agent/deny.toml weicht von tools/licenses/allowlist.json ab:",
    );
    console.error("  erwartet: " + expected.join(", "));
    console.error("  gefunden: " + actual.join(", "));
    process.exit(1);
  }
  console.log("Lizenzlisten synchron.");
}
