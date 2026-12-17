// Capture the screenshots in docs/screenshots from a portal filled by seed.py.
//
//   WEB=http://localhost:5173 EMAIL=admin@example.test PASSWORD=... node scripts/screenshots/capture.js [name ...]
//
// Needs Playwright with Chromium; set PLAYWRIGHT to its module path if it isn't installed
// where Node can find it. Names limit the run to those screenshots.
const path = require('path');
const fs = require('fs');
const { chromium } = require(process.env.PLAYWRIGHT || 'playwright');
const WORK = path.resolve(process.env.WORK || '.screenshots-work');
const ids = JSON.parse(fs.readFileSync(path.join(WORK, 'ids.json')));
const pw = process.env.PASSWORD, email = process.env.EMAIL;
if (!pw || !email) { console.error('Set EMAIL and PASSWORD to an admin account.'); process.exit(1) }
const B = process.env.WEB || 'http://localhost:5173', OUT = path.join(__dirname, '../../docs/screenshots/');
const only = process.argv.slice(2);
(async () => {
  const browser = await chromium.launch();
  const ctx = await browser.newContext({ viewport: { width: 1440, height: 900 }, deviceScaleFactor: 1, colorScheme: 'light' });
  const page = await ctx.newPage();
  const r = await page.request.post(B + '/api/auth/login', { data: { email, password: pw }, headers: { Origin: B } });
  if (!r.ok()) throw new Error('login ' + r.status());
  const shot = async (name, url, prep) => {
    if (only.length && !only.includes(name)) return;
    if (url) { await page.goto(B + url); await page.waitForLoadState('networkidle'); }
    if (prep) await prep();
    await page.waitForTimeout(600);
    await page.screenshot({ path: OUT + name + '.png' });
    console.log('saved', name);
  };
  const click = (t, o = {}) => page.getByRole('button', { name: t, exact: !!o.exact }).first().click();
  await shot('greetings', '/greetings');
  await shot('editor', '/greetings/' + ids.day);
  await shot('variables', '/greetings/' + ids.day, () => click('Variables'));
  await shot('timeline', '/greetings/' + ids.day, async () => { await page.getByText('Timeline', { exact: true }).first().click(); await page.waitForTimeout(1500) });
  await shot('history', '/greetings/' + ids.after_hours, async () => { await page.getByText('History', { exact: false }).first().click(); await page.waitForTimeout(800) });
  await shot('customer', '/customers/' + ids.harbourview);
  await shot('project', '/projects/' + ids.project);
  await shot('requests', '/requests/' + ids.request);
  await shot('speech-rules', '/speech');
  await shot('library', '/library');
  await shot('wizard', '/customers/' + ids.harbourview + '/draft');
  await shot('draft-with-ai', '/greetings/' + ids.cedar_day, async () => {
    await click('Draft with AI');
    await page.getByRole('radio', { name: 'Fix for speech' }).click();
    await click('Draft', { exact: true });
    await page.getByRole('button', { name: 'Replace script' }).waitFor({ timeout: 240000 });
  });
  // The customer's view of a share link: a fresh context with no sign-in.
  if (!only.length || only.includes('share')) {
    const pub = await browser.newContext({ viewport: { width: 1440, height: 900 }, colorScheme: 'light' });
    const p = await pub.newPage();
    await p.goto(B + '/share/' + ids.share_token); await p.waitForLoadState('networkidle'); await p.waitForTimeout(600);
    await p.screenshot({ path: OUT + 'share.png' }); console.log('saved share');
  }
  await browser.close();
})().catch((e) => { console.error(e); process.exit(1) });
