// `make bench-site`: what the built page costs a visitor and whether a real
// browser reproduces M14's similarities. Drives the page itself through all
// 32 preloaded pairs with the real model and writes
// eval/results/m16-site/summary.json. About half a minute.
import { execFileSync, spawn } from 'node:child_process';
import { mkdir, readFile, writeFile } from 'node:fs/promises';
import os from 'node:os';
import path from 'node:path';
import { gzipSync } from 'node:zlib';
import { chromium } from '@playwright/test';

const root = path.resolve(import.meta.dirname, '../..');
const out = path.join(root, 'eval/results/m16-site/summary.json');
const port = 4175;
const url = `http://127.0.0.1:${port}/`;
const git = (...args) => execFileSync('git', args, { cwd: root, encoding: 'utf8' }).trim();
const dirty = git('status', '--porcelain', '--untracked-files=no', '--', '.', ':(exclude)eval/results') !== '';
const read = async (p) => JSON.parse(await readFile(path.join(root, p), 'utf8'));
const cache = await read('site/dist/data/cache.json');
const port14 = await read('eval/results/m14-cache-port/summary.json');

const server = spawn(process.execPath, [path.join(root, 'site/node_modules/vite/bin/vite.js'), 'preview', '--host', '127.0.0.1', '--port', String(port), '--strictPort'], { cwd: path.join(root, 'site'), stdio: 'ignore' });
let browser;
try {
  for (let i = 0; ; i++) {
    if (await fetch(url).then((r) => r.ok, () => false)) break;
    if (i > 50) throw new Error('the preview server did not start');
    await new Promise((r) => setTimeout(r, 100));
  }
  browser = await chromium.launch();
  const page = await browser.newPage();
  const seen = new Set();
  page.on('request', (r) => { if (r.url().startsWith(url)) seen.add(decodeURI(new URL(r.url()).pathname)); });
  const sizes = async (names) => {
    const files = [];
    for (const name of names) {
      const bytes = await readFile(path.join(root, 'site/dist', name === '/' ? 'index.html' : name));
      files.push({ file: name.replace(/^\//, '') || 'index.html', bytes: bytes.length, gzip_bytes: gzipSync(bytes, { level: 6 }).length });
    }
    return files.sort((a, b) => b.bytes - a.bytes);
  };

  const starts = [];
  for (let i = 0; i < 5; i++) {
    const start = performance.now();
    await page.goto(url);
    await page.locator('#verdict [data-status]').waitFor();
    starts.push(performance.now() - start);
  }
  const first = new Set(seen);

  // One slider step: a lookup in the gateway, without drawing.
  const lookups = await page.evaluate(({ pair, threshold }) => {
    const request = JSON.stringify({ stored: [{ text: pair.a, vector: pair.vector_a }], sent: { text: pair.b, vector: pair.vector_b }, threshold, match_numbers: true });
    const ms = [];
    for (let i = 0; i < 300; i++) {
      const start = performance.now();
      globalThis.switchboard.lookup(request);
      ms.push(performance.now() - start);
    }
    return ms.slice(100);
  }, { pair: cache.pairs[0], threshold: cache.threshold });

  await page.locator('#threshold-presets button', { hasText: 'calibrated' }).click();
  await page.locator('#guard').uncheck();
  await page.locator('#own').click();
  const pairs = [];
  const embeds = [];
  for (const p of cache.pairs) {
    await page.locator('#stored-own').fill(p.a);
    await page.locator('#sent-own').fill(p.b);
    await page.locator('#embed').click();
    const result = page.locator('#verdict [data-status]');
    await result.waitFor({ timeout: 60_000 });
    const cos = Number(await result.getAttribute('data-similarity'));
    pairs.push({ id: p.id, recorded: p.cos, cos, hit: (await result.getAttribute('data-status')) !== 'miss', recorded_hit: p.cos >= cache.threshold });
    embeds.push(Number(/in (\d+) ms/.exec(await page.locator('#embed-status').textContent())[1]) / 2);
  }
  const median = (xs) => xs.toSorted((a, b) => a - b)[Math.ceil(xs.length / 2) - 1];
  const round = (x, digits) => Number(x.toFixed(digits));
  const cpus = os.cpus();
  const summary = {
    commit: git('rev-parse', '--short', 'HEAD') + (dirty ? '-dirty' : ''),
    date: new Date().toISOString().replace(/\.\d+Z$/, 'Z'),
    command: 'make bench-site',
    cpu_model: cpus[0].model, num_cpu: cpus.length,
    browser: `Chromium ${browser.version()}`,
    recorded_on: port14.hardware.cpu_model,
    threshold: cache.threshold, bar: 0.0005,
    max_difference: round(Math.max(...pairs.map((p) => Math.abs(p.cos - p.recorded))), 9),
    changed_side: pairs.filter((p) => p.hit !== p.recorded_hit).length,
    start_ms_median: round(median(starts), 0),
    lookup_ms_median: round(median(lookups), 2),
    // The first text also warms the runtime up.
    embed_ms_median: round(median(embeds.slice(1)), 1),
    first_view: await sizes(first),
    on_typing: await sizes([...seen].filter((f) => !first.has(f))),
    pairs,
  };
  await mkdir(path.dirname(out), { recursive: true });
  await writeFile(out, `${JSON.stringify(summary, null, 2)}\n`);
  console.log(`largest difference ${summary.max_difference}, ${summary.changed_side} of ${pairs.length} pairs changed side; wrote ${path.relative(root, out)}`);
} finally {
  await browser?.close();
  server.kill();
}
