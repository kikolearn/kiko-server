// Records the README demo GIF: a teacher starts the example quiz on a laptop (left) while a
// student plays it on a phone (right). Needs a running Kiko server with a fresh database
// (the quick start: `docker compose up -d`), Node 20+, Playwright and ffmpeg.
//
//   npm install && npx playwright install chromium   (once)
//   KIKO_URL=http://localhost:8080 node record.mjs
//
// Output: ../../docs/images/kiko-demo.gif. Every name here is made up.
import { chromium, devices } from 'playwright';
import { execFileSync } from 'node:child_process';
import { mkdtempSync, readdirSync, mkdirSync } from 'node:fs';
import { tmpdir } from 'node:os';
import { join, dirname } from 'node:path';
import { fileURLToPath } from 'node:url';

// Settings ----------------------------------------------------------------------------------------
const BASE = process.env.KIKO_URL ?? 'http://localhost:8080';
const TEACHER = { name: 'Ms Rivera', email: `rivera.${Date.now()}@example.com`, password: 'demo-password-123' };
const STUDENT = 'Aiko';
const CLASSMATES = ['Mateo', 'Leila', 'Sipho']; // join and answer in the background
const LAPTOP = { width: 900, height: 640 };
const PHONE = { width: 390, height: 640 }; // same height as the laptop, so the two sit side by side
const FPS = 12;
const GIF_WIDTH = 1000;
const OUT = join(dirname(fileURLToPath(import.meta.url)), '../../docs/images/kiko-demo.gif');

const pause = (ms) => new Promise((r) => setTimeout(r, ms));
const work = mkdtempSync(join(tmpdir(), 'kiko-gif-'));

const browser = await chromium.launch();

// 1. A teacher account (the server gives every new teacher an example quiz). Not recorded.
const setup = await browser.newContext({ viewport: LAPTOP });
const s = await setup.newPage();
await s.goto(`${BASE}/teach/sign-up?next=/teach`);
await s.fill('form[action="/teach/sign-up"] input[name=name]', TEACHER.name);
await s.fill('form[action="/teach/sign-up"] input[name=email]', TEACHER.email);
await s.fill('form[action="/teach/sign-up"] input[name=password]', TEACHER.password);
await s.click('form[action="/teach/sign-up"] button[type=submit]');
await s.waitForURL(`${BASE}/teach`);
const signedIn = await setup.storageState();
await setup.close();

// 2. Both screens recorded from the same moment.
const laptop = await browser.newContext({ viewport: LAPTOP, storageState: signedIn,
  recordVideo: { dir: join(work, 'laptop'), size: LAPTOP } });
const phone = await browser.newContext({ ...devices['iPhone 13'], viewport: PHONE,
  recordVideo: { dir: join(work, 'phone'), size: PHONE } });
const t = await laptop.newPage();
const p = await phone.newPage();
const started = Date.now();
await Promise.all([t.goto(`${BASE}/teach`), p.goto(`${BASE}/play`)]);
await pause(1200);

// The teacher opens the example quiz and starts a game.
await t.click('text=Example: past simple');
await t.waitForLoadState('networkidle');
await pause(900);
await t.click('text=Start a game');
await t.waitForURL(/\/teach\/games\//);
const code = t.url().split('/').pop();
await pause(1500);

// Classmates join in the background (not recorded) and answer, so the teacher's list fills up.
const others = await Promise.all(CLASSMATES.map(async (name, i) => {
  const c = await browser.newContext({ ...devices['iPhone 13'] });
  const pg = await c.newPage();
  await pg.goto(`${BASE}/play/${code}`);
  await pg.fill('input[name=name]', name);
  await pg.click('button[type=submit]');
  return { c, pg, i };
}));

// The student joins on the phone.
await p.goto(`${BASE}/play/${code}`);
await pause(600);
await p.locator('input[name=name]').pressSequentially(STUDENT, { delay: 120 });
await pause(300);
await p.click('button[type=submit]');
await p.waitForSelector('form.options button');
await pause(1400);

// Question 1: the right answer (the first option is right in the example quiz's first question).
await p.locator('form.options button').first().click();
await p.waitForSelector('text=Next question');
await pause(1600);
await p.click('text=Next question');
await p.waitForSelector('form.options button');
await pause(1200);

// Classmates answer a question or two meanwhile.
await Promise.all(others.map(async ({ pg, i }) => {
  for (let q = 0; q <= i % 2; q++) {
    await pg.locator('form.options button').nth(q % 2).click();
    await pg.click('text=Next question');
  }
}));

// Question 2: a wrong answer, so the phone shows why.
await p.locator('form.options button').last().click();
await p.waitForSelector('text=Next question');
await pause(1000);

// The teacher's screen scrolls down to the players, who appear by themselves.
await t.locator('text=Players').first().scrollIntoViewIfNeeded();
await t.mouse.wheel(0, 400);
await pause(3200);
const seconds = (Date.now() - started) / 1000;

for (const { c } of others) await c.close();
await laptop.close();
await phone.close();
await browser.close();

// 3. Side by side, then a GIF with its own colour palette.
const video = (dir) => join(work, dir, readdirSync(join(work, dir))[0]);
mkdirSync(dirname(OUT), { recursive: true });
const trim = Math.max(0, seconds - 15).toFixed(2); // keep about the last 15 seconds
execFileSync('ffmpeg', ['-y', '-loglevel', 'error', '-ss', trim, '-i', video('laptop'), '-ss', trim, '-i', video('phone'),
  '-filter_complex',
  `[0:v]pad=iw+16:ih:0:0:color=0xe5e7eb[l];[l][1:v]hstack=inputs=2,fps=${FPS},scale=${GIF_WIDTH}:-1:flags=lanczos,split[a][b];` +
  '[a]palettegen=stats_mode=diff[pal];[b][pal]paletteuse=dither=bayer:bayer_scale=5',
  OUT]);
console.log(`wrote ${OUT}`);
