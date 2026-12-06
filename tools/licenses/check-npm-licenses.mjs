#!/usr/bin/env node
// Prüft die Lizenzen aller installierten npm-Pakete (direkt und transitiv,
// Laufzeit und Build) gegen tools/licenses/allowlist.json.
// Aufruf: node tools/licenses/check-npm-licenses.mjs <projektordner>
// Exit-Code 1, wenn ein Paket keine oder eine nicht erlaubte Lizenz hat.
import { existsSync, readdirSync, readFileSync } from "node:fs";
import { dirname, join } from "node:path";
import { fileURLToPath } from "node:url";

const here = dirname(fileURLToPath(import.meta.url));
const allow = JSON.parse(readFileSync(join(here, "allowlist.json"), "utf8"));
const allowed = new Set(allow.allowed);
const exceptions = allow.packageExceptions ?? {};

/** Bewertet einen SPDX-Ausdruck mit AND/OR und Klammern. */
export function spdxAllowed(expr, isAllowed) {
  const tokens = expr.replace(/[()]/g, " $& ").trim().split(/\s+/);
  let pos = 0;
  const peek = () => tokens[pos];
  function primary() {
    const t = tokens[pos++];
    if (t === "(") {
      const v = orExpr();
      if (tokens[pos++] !== ")")
        throw new Error(`ungültiger Ausdruck: ${expr}`);
      return v;
    }
    if (!t || t === ")" || t === "AND" || t === "OR")
      throw new Error(`ungültiger Ausdruck: ${expr}`);
    // "WITH"-Ausnahmen (z. B. LLVM-exception) erweitern Rechte nur; die
    // Basislizenz entscheidet.
    if (peek() === "WITH") pos += 2;
    return isAllowed(t.replace(/\+$/, ""));
  }
  function andExpr() {
    let v = primary();
    while (peek() === "AND") {
      pos++;
      v = primary() && v;
    }
    return v;
  }
  function orExpr() {
    let v = andExpr();
    while (peek() === "OR") {
      pos++;
      v = andExpr() || v;
    }
    return v;
  }
  const result = orExpr();
  if (pos !== tokens.length) throw new Error(`ungültiger Ausdruck: ${expr}`);
  return result;
}

function licenseOf(pkg) {
  if (typeof pkg.license === "string") return pkg.license;
  if (pkg.license && typeof pkg.license.type === "string")
    return pkg.license.type;
  if (Array.isArray(pkg.licenses) && pkg.licenses.length > 0)
    return pkg.licenses.map((l) => l.type ?? l).join(" OR ");
  return null;
}

function* packages(dir) {
  if (!existsSync(dir)) return;
  for (const name of readdirSync(dir)) {
    if (name.startsWith(".")) continue;
    const p = join(dir, name);
    if (name.startsWith("@")) {
      yield* packages(p);
      continue;
    }
    const pj = join(p, "package.json");
    if (!existsSync(pj)) continue;
    yield JSON.parse(readFileSync(pj, "utf8"));
    yield* packages(join(p, "node_modules"));
  }
}

export function check(projectDir) {
  const problems = [];
  let count = 0;
  for (const pkg of packages(join(projectDir, "node_modules"))) {
    count++;
    const id = `${pkg.name}@${pkg.version}`;
    const lic = licenseOf(pkg);
    const exc = exceptions[pkg.name];
    if (exc && exc.license === lic) continue;
    if (!lic) {
      problems.push(`${id}: keine Lizenzangabe`);
      continue;
    }
    let ok = false;
    try {
      ok = spdxAllowed(lic, (l) => allowed.has(l));
    } catch (e) {
      problems.push(`${id}: ${e.message}`);
      continue;
    }
    if (!ok) problems.push(`${id}: Lizenz "${lic}" ist nicht erlaubt`);
  }
  return { count, problems };
}

if (process.argv[1] === fileURLToPath(import.meta.url)) {
  const dir = process.argv[2];
  if (!dir) {
    console.error("Aufruf: check-npm-licenses.mjs <projektordner>");
    process.exit(2);
  }
  const { count, problems } = check(dir);
  if (count === 0) {
    console.error("Keine Pakete gefunden. Erst 'npm ci' ausführen.");
    process.exit(2);
  }
  if (problems.length > 0) {
    console.error(
      `Lizenzprüfung fehlgeschlagen (${problems.length} von ${count} Paketen):`,
    );
    for (const p of problems) console.error("  - " + p);
    process.exit(1);
  }
  console.log(`Lizenzprüfung bestanden: ${count} Pakete.`);
}
