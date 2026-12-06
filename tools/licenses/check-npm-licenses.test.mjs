// Tests für die npm-Lizenzprüfung, inklusive Negativtests.
// Aufruf: node --test tools/licenses/
import { test } from "node:test";
import assert from "node:assert/strict";
import { mkdtempSync, mkdirSync, writeFileSync } from "node:fs";
import { tmpdir } from "node:os";
import { join } from "node:path";
import { check, spdxAllowed } from "./check-npm-licenses.mjs";

const ok = (l) => ["MIT", "Apache-2.0"].includes(l);

test("SPDX: einfache und zusammengesetzte Ausdrücke", () => {
  assert.equal(spdxAllowed("MIT", ok), true);
  assert.equal(spdxAllowed("GPL-2.0-only", ok), false);
  assert.equal(spdxAllowed("MIT OR GPL-2.0-only", ok), true);
  assert.equal(spdxAllowed("MIT AND GPL-2.0-only", ok), false);
  assert.equal(spdxAllowed("(MIT OR GPL-2.0-only) AND Apache-2.0", ok), true);
  assert.equal(spdxAllowed("Apache-2.0 WITH LLVM-exception", ok), true);
  assert.throws(() => spdxAllowed("MIT OR", ok));
  assert.throws(() => spdxAllowed("(MIT", ok));
});

function fixture(pkgs) {
  const dir = mkdtempSync(join(tmpdir(), "lic-"));
  for (const p of pkgs) {
    const d = join(dir, "node_modules", p.name);
    mkdirSync(d, { recursive: true });
    writeFileSync(join(d, "package.json"), JSON.stringify(p));
  }
  return dir;
}

test("erlaubte Lizenzen bestehen", () => {
  const dir = fixture([
    { name: "a", version: "1.0.0", license: "MIT" },
    { name: "@scope/b", version: "1.0.0", license: "Apache-2.0" },
  ]);
  assert.deepEqual(check(dir), { count: 2, problems: [] });
});

test("Negativtest: unerlaubte und fehlende Lizenz werden erkannt", () => {
  const dir = fixture([
    { name: "gut", version: "1.0.0", license: "MIT" },
    {
      name: "proprietaer",
      version: "1.0.0",
      license: "SEE LICENSE IN EULA.txt",
    },
    { name: "ssplizenz", version: "1.0.0", license: "SSPL-1.0" },
    { name: "ohne", version: "1.0.0" },
  ]);
  const { problems } = check(dir);
  assert.equal(problems.length, 3);
  assert.match(problems.join("\n"), /proprietaer/);
  assert.match(problems.join("\n"), /ssplizenz/);
  assert.match(problems.join("\n"), /ohne@1.0.0: keine Lizenzangabe/);
});

test("Ausnahme gilt nur für das benannte Paket mit genau dieser Lizenz", () => {
  const dir = fixture([
    { name: "caniuse-lite", version: "1.0.0", license: "CC-BY-4.0" },
    { name: "anderes", version: "1.0.0", license: "CC-BY-4.0" },
  ]);
  const { problems } = check(dir);
  assert.deepEqual(problems, [
    'anderes@1.0.0: Lizenz "CC-BY-4.0" ist nicht erlaubt',
  ]);
});

test("deny.toml-Parser liest die allow-Liste", async () => {
  const { denyAllowList } = await import("./check-allowlist-sync.mjs");
  const toml =
    '[licenses]\nallow = [\n  "MIT",\n  # Kommentar\n  "Apache-2.0",\n]\nconfidence-threshold = 0.9\n';
  assert.deepEqual(denyAllowList(toml), ["Apache-2.0", "MIT"]);
});
