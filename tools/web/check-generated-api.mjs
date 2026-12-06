// Prüft, ob web/src/api/schema.gen.ts zum aktuellen API-Vertrag passt.
// Aufruf aus web/: node ../tools/web/check-generated-api.mjs
// Erzeugt die Datei in ein temporäres Verzeichnis und vergleicht byte-genau.
import { execFileSync } from "node:child_process";
import { mkdtempSync, readFileSync, rmSync } from "node:fs";
import { tmpdir } from "node:os";
import { join } from "node:path";

const committed = "src/api/schema.gen.ts";
const dir = mkdtempSync(join(tmpdir(), "daemonica-api-"));
try {
  const out = join(dir, "schema.gen.ts");
  execFileSync(
    process.execPath,
    [
      "node_modules/openapi-typescript/bin/cli.js",
      "../api/openapi.yaml",
      "-o",
      out,
    ],
    {
      stdio: ["ignore", "ignore", "inherit"],
    },
  );
  if (!readFileSync(out).equals(readFileSync(committed))) {
    console.error(
      `${committed} ist veraltet. Bitte "npm run api:generate" ausführen und committen.`,
    );
    process.exit(1);
  }
  console.log(`${committed} ist aktuell.`);
} finally {
  rmSync(dir, { recursive: true, force: true });
}
