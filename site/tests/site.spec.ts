import { readFileSync } from 'node:fs';
import { expect, type Page, test } from '@playwright/test';
import type { CacheData, OverheadData, RouterData, TraceData } from '../src/data';

const read = (path: string): unknown => JSON.parse(readFileSync(new URL(path, import.meta.url), 'utf8'));
const cache = read('../dist/data/cache.json') as CacheData;
const router = read('../dist/data/router.json') as RouterData;
const trace = read('../dist/data/trace.json') as TraceData;
const overhead = read('../dist/data/overhead.json') as OverheadData;

interface Parity {
  lookups: { pair: string; threshold: number; match_numbers: boolean; result: unknown }[];
  routes: { question: string; targets: number[]; models: string[] }[];
}
const parity = read('./parity.json') as Parity;

/** Opens the page and fails the test on any error or foreign request. */
async function open(page: Page): Promise<string[]> {
  const problems: string[] = [];
  page.on('pageerror', (e) => problems.push(e.message));
  page.on('console', (m) => { if (m.type() === 'error') problems.push(m.text()); });
  page.on('request', (r) => { if (!/^(http:\/\/127\.0\.0\.1:4173\/|data:|blob:)/.test(r.url())) problems.push(`request to ${r.url()}`); });
  await page.goto('./');
  await expect(page.locator('#gateway-status')).toContainText('The gateway is running');
  return problems;
}
const status = (page: Page) => page.locator('#verdict [data-status]');
const slide = (page: Page, id: string, index: number) => page.locator(id).fill(String(index));

test('an adversarial pair hits at a guessed threshold and misses at the calibrated one', async ({ page }) => {
  const requests: string[] = [];
  page.on('request', (r) => requests.push(r.url()));
  const problems = await open(page);
  await expect(page.locator('#threshold-value')).toHaveText('0.9500');
  await expect(status(page)).toHaveAttribute('data-status', 'hit-semantic');
  await expect(status(page)).toContainText('False hit');
  const paws = cache.sets[0];
  const falseHits = (t: number) => paws?.guarded.false_hit[cache.thresholds.indexOf(t)]?.[0].toLocaleString('en') ?? '?';
  await expect(page.locator('#rates tr[data-set="paws-wiki"]')).toContainText(`${falseHits(0.95)} of`);

  await page.getByRole('button', { name: 'calibrated' }).click();
  await expect(page.locator('#threshold-value')).toHaveText(cache.threshold.toFixed(4));
  await expect(status(page)).toHaveAttribute('data-status', 'miss');
  await expect(page.locator('#rates tr[data-set="paws-wiki"]')).toContainText(`${falseHits(cache.threshold)} of`);
  expect(requests.filter((u) => u.includes('.onnx')), 'the model is not needed for the examples').toEqual([]);
  expect(problems).toEqual([]);
});

test('the number guard refuses a pair the similarity would serve', async ({ page }) => {
  await open(page);
  await page.locator('#pair').selectOption('gsm-0-twin');
  await expect(status(page)).toHaveAttribute('data-status', 'miss');
  await expect(page.locator('#verdict')).toContainText('The numbers differ');
  await page.locator('#guard').uncheck();
  await expect(status(page)).toHaveAttribute('data-status', 'hit-semantic');
});

test('WebAssembly answers what native Go answers', async ({ page }) => {
  await open(page);
  const got = await page.evaluate(({ pairs, lookups, questions, routes }) => {
    const gw = globalThis.switchboard;
    if (!gw) throw new Error('no gateway');
    return {
      lookups: lookups.map((l) => {
        const p = pairs.find((x) => x.id === l.pair);
        return JSON.parse(gw.lookup(JSON.stringify({
          stored: [{ text: p?.a, vector: p?.vector_a }], sent: { text: p?.b, vector: p?.vector_b }, threshold: l.threshold, match_numbers: l.match_numbers,
        }))) as unknown;
      }),
      routes: routes.map((r) => {
        const q = questions.find((x) => x.id === r.question);
        return r.targets.map((target) => (JSON.parse(gw.route(JSON.stringify({ text: q?.text, vector: q?.vector, target }))) as { model: string }).model);
      }),
    };
  }, { pairs: cache.pairs, lookups: parity.lookups, questions: router.questions, routes: parity.routes });
  expect(got.lookups).toEqual(parity.lookups.map((l) => l.result));
  expect(got.routes).toEqual(parity.routes.map((r) => r.models));
});

test("the router's choice changes with the target", async ({ page }) => {
  await open(page);
  const chosen = page.locator('#route tr.chosen');
  await slide(page, '#target', 0);
  await expect(chosen).toHaveAttribute('data-model', router.models[0] ?? '');
  await slide(page, '#target', router.frontier.length - 1);
  await expect(chosen).toHaveAttribute('data-model', router.best);
  await expect(page.locator('#held-out')).toContainText(`${(100 * (router.frontier.at(-1)?.accuracy ?? 0)).toFixed(1)}% right`);
});

test('the replayed requests add up to the recorded figures', async ({ page }) => {
  await open(page);
  for (const [name, run] of [['Cache off', trace.off], ['Cache on', trace.on]] as const) {
    const row = page.locator(`#trace-table tr[data-run="${name}"]`);
    for (const v of [run.stats.mean_ms, run.stats.p50_ms, run.stats.p99_ms]) await expect(row).toContainText(`${v.toFixed(2)} ms`);
    await expect(row).toContainText(`${((100 * run.hits) / run.stats.count).toFixed(1)}%`);
  }
  await slide(page, '#time', 10);
  await expect(page.locator('#trace-table tr[data-run="Cache on"]')).toContainText('2,000');
  await page.getByRole('button', { name: 'Replay' }).click();
  await expect(page.locator('#trace-table tr[data-run="Cache on"]')).not.toContainText('2,000');
  await expect(page.locator('#overhead')).toContainText(overhead.arms[1]?.p50 ?? '?');
});

test('the model embeds in the page as it did in the recording, and typed prompts use it', async ({ page }) => {
  const downloads: string[] = [];
  page.on('request', (r) => { if (r.url().endsWith('.onnx')) downloads.push(r.url()); });
  const problems = await open(page);
  await page.getByRole('button', { name: 'Embed ten pairs' }).click();
  await expect(page.locator('#check-status')).toContainText(/Largest difference|did not work/, { timeout: 45_000 });
  await expect(page.locator('#check-status')).toContainText('the recorded rates apply here');
  const rows = await page.locator('#check-table tr[data-pair]').evaluateAll((trs) => trs.map((tr) => ({ id: tr.getAttribute('data-pair'), cos: Number(tr.getAttribute('data-cos')) })));
  expect(rows).toHaveLength(10);
  expect(downloads).toHaveLength(1);
  for (const r of rows) {
    const want = cache.pairs.find((p) => p.id === r.id)?.cos ?? NaN;
    expect(Math.abs(r.cos - want), r.id ?? '').toBeLessThanOrEqual(0.0005);
  }

  await page.getByRole('button', { name: 'Write your own' }).click();
  await page.getByLabel('Already answered').fill('How do I reverse a list in Python?');
  await page.getByLabel('Arrives next').fill('How do I reverse a string in Python?');
  await expect(status(page)).toHaveCount(0);
  await page.getByRole('button', { name: 'Look it up' }).click();
  await expect(status(page)).toHaveAttribute('data-status', 'miss');
  const cos = Number(await status(page).getAttribute('data-similarity'));
  expect(cos).toBeGreaterThan(0.5);
  expect(cos).toBeLessThan(0.95);
  await page.getByLabel('Arrives next').fill('How do I reverse a list in Python?');
  await page.getByRole('button', { name: 'Look it up' }).click();
  await expect(status(page)).toHaveAttribute('data-status', 'hit-exact');
  expect(problems).toEqual([]);
});

for (const [what, glob] of [['model', '**/*.onnx'], ['tokenizer', '**/tokenizer.json'], ['runtime', '**/ort-wasm*.wasm']] as const) {
  test(`a failed ${what} download says so and can be retried`, async ({ page }) => {
    await open(page);
    await page.route(glob, (r) => r.fulfill({ status: 503 }));
    await page.getByRole('button', { name: 'Write your own' }).click();
    await page.getByRole('button', { name: 'Look it up' }).click();
    await expect(page.locator('#embed-status')).toContainText('could not be downloaded (HTTP 503)');
    await page.unroute(glob);
    await page.getByRole('button', { name: 'Look it up' }).click();
    await expect(page.locator('#embed-status')).toContainText('Embedded both here', { timeout: 45_000 });
  });
}

test('a phone-width page does not scroll sideways', async ({ page }) => {
  await page.setViewportSize({ width: 360, height: 740 });
  await open(page);
  expect(await page.evaluate(() => document.documentElement.scrollWidth - document.documentElement.clientWidth)).toBeLessThanOrEqual(0);
});
