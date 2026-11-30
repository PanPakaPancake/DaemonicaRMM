// Startet Chromium (Playwright) und öffnet die Viewer-Seite. Nur Testwerkzeug.
// Aufruf: node run.cjs <url> <timeout-ms>
const { chromium } = require('playwright');
(async () => {
  const [url, timeout] = [process.argv[2], Number(process.argv[3] || 30000)];
  const browser = await chromium.launch();
  const page = await browser.newPage();
  page.on('console', (m) => console.error('[page]', m.text()));
  await page.goto(url);
  await page.waitForTimeout(timeout);
  await browser.close();
})().catch((e) => { console.error(e); process.exit(1); });
