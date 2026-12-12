// A real browser plays a tour on a running Kiko server (by default the public demo) and checks
// that the map tiles really load: OpenStreetMap answers 200 (not "403 Access blocked"), every
// tile request carries our address as Referer, and the map shows the attribution.
//
//   node map-tiles.mjs [https://your-kiko-server]       (needs PUBLIC_DEMO=on there: "Try it now")
//
// MOCK_TILES=1 answers the tile requests with a blank image instead of asking OpenStreetMap
// (for machines that can't reach it); the Referer and attribution are still checked.
import { chromium } from 'playwright';

const SERVER = (process.argv[2] || process.env.KIKO_URL || 'https://kiko-demo-app76335lq-ew.a.run.app').replace(/\/$/, '');
const TILES = /^https:\/\/tile\.openstreetmap\.org\//;
const ENOUGH_TILES = 4;
const WAIT_MS = 20_000;
const PNG = Buffer.from('iVBORw0KGgoAAAANSUhEUgAAAAEAAAABCAQAAAC1HAwCAAAAC0lEQVR42mNkYAAAAAYAAjCB0C8AAAAASUVORK5CYII=', 'base64');

function fail(why) {
  console.error('FAIL:', why);
  process.exitCode = 1;
}

const browser = await chromium.launch();
try {
  // A teacher: a guest account with the example tour, then a game from it.
  const teacher = await (await browser.newContext()).newPage();
  await teacher.goto(SERVER + '/teach/sign-in');
  await Promise.all([teacher.waitForURL(/\/teach$/), teacher.getByRole('button', { name: /Try it now/ }).click()]);
  const tourLink = await teacher.locator('a[href^="/tour?tour="]').first().getAttribute('href');
  if (!tourLink) throw new Error('no example tour on the teacher page');
  await teacher.goto(SERVER + tourLink);
  await Promise.all([teacher.waitForURL(/\/teach\/games\//), teacher.getByRole('button', { name: /Start this tour/ }).click()]);
  const code = teacher.url().split('/teach/games/')[1].split(/[?#]/)[0];
  console.log('game', code);

  // A player opens the tour and watches the map.
  const player = await (await browser.newContext({ geolocation: { latitude: 51.4826, longitude: -0.0077 }, permissions: ['geolocation'] })).newPage();
  const tiles = [];
  if (process.env.MOCK_TILES) {
    await player.route(TILES, (route) => route.fulfill({ status: 200, contentType: 'image/png', body: PNG }));
  }
  player.on('response', async (res) => {
    if (TILES.test(res.url())) tiles.push({ url: res.url(), status: res.status(), referer: (await res.request().allHeaders())['referer'] || null });
  });
  await player.goto(`${SERVER}/play/tour/${code}`);
  await player.fill('#name', 'Map check');
  await Promise.all([player.waitForSelector('#map'), player.getByRole('button').first().click()]);
  const until = Date.now() + WAIT_MS;
  while (tiles.length < ENOUGH_TILES && Date.now() < until) await player.waitForTimeout(250);

  console.log(`${tiles.length} tiles:`, tiles.slice(0, 3));
  if (tiles.length < ENOUGH_TILES) fail(`only ${tiles.length} map tiles were asked for`);
  const origin = new URL(SERVER).origin;
  for (const t of tiles) {
    if (t.status !== 200) fail(`tile ${t.url} → HTTP ${t.status}`);
    if (!t.referer || !t.referer.startsWith(origin)) fail(`tile ${t.url} sent Referer ${t.referer}`);
  }
  const attribution = await player.locator('.leaflet-control-attribution').innerText().catch(() => '');
  if (!/OpenStreetMap/.test(attribution)) fail(`no OpenStreetMap attribution on the map ("${attribution}")`);
  const href = await player.locator('.leaflet-control-attribution a[href="https://www.openstreetmap.org/copyright"]').count();
  if (!href) fail('the attribution does not link to https://www.openstreetmap.org/copyright');
  if (!process.exitCode) console.log('OK: map tiles load with a Referer and attribution');
} catch (e) {
  fail(e.message);
} finally {
  await browser.close();
}
