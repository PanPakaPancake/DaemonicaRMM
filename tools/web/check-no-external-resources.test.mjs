import { test } from "node:test";
import assert from "node:assert/strict";
import { findExternal } from "./check-no-external-resources.mjs";

test("lokale Ressourcen sind erlaubt", () => {
  assert.deepEqual(
    findExternal('<script type="module" src="/assets/index.js"></script>'),
    [],
  );
  assert.deepEqual(findExternal("a{background:url(/assets/x.svg)}"), []);
});

test("Negativtest: externe Skripte, Fonts und Stylesheets werden erkannt", () => {
  assert.ok(
    findExternal('<script src="https://cdn.example.org/x.js"></script>')
      .length >= 1,
  );
  assert.ok(
    findExternal('<link rel="stylesheet" href="//fonts.example.com/css">')
      .length >= 1,
  );
  assert.ok(
    findExternal('@import url("https://fonts.example.com/css2");').length >= 1,
  );
  assert.ok(
    findExternal("@font-face{src:url(https://fonts.example.com/a.woff2)}")
      .length >= 1,
  );
});
