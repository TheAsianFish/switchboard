import { curve } from './curve';
import type { CacheData, Pair, RateRow } from './data';
import { at, byId, h, megabytes, percent, provenance } from './dom';
import type { Embed } from './embedder';
import type { Gateway, Prompt } from './gateway';
import { markDifferences } from './words';

const setNames: Record<string, string> = {
  'paws-wiki': 'PAWS-Wiki sentences',
  'gsm8k-perturb': 'GSM8K maths problems',
};

/** The largest similarity difference that still counts as the same build. */
const agreement = 0.0005;
const checkPairs = 5;

interface Question {
  stored: Prompt;
  sent: Prompt;
  /** Whether both ask the same thing; unknown for typed prompts. */
  same?: boolean;
}

export function cachePanel(data: CacheData, gateway: Promise<Gateway>): void {
  const slider = byId('threshold', HTMLInputElement);
  const guard = byId('guard', HTMLInputElement);
  const select = byId('pair', HTMLSelectElement);
  const verdict = byId('verdict', HTMLDivElement);
  let current: Question | null = null;
  let loaded: Gateway | null = null;

  slider.max = String(data.thresholds.length - 1);
  const threshold = () => at(data.thresholds, slider.valueAsNumber);
  const setThreshold = (t: number) => {
    slider.valueAsNumber = data.thresholds.indexOf(t);
    render();
  };

  const draw = curve(byId('curve', HTMLDivElement), data.thresholds, 'similarity needed for a hit', (t) => `at ${t.toFixed(4)}`);
  const presets = byId('threshold-presets', HTMLDivElement);
  const presetButtons = [
    { t: data.guess, label: `${data.guess.toFixed(2)}, a guess` },
    { t: data.threshold, label: `${data.threshold}, calibrated` },
  ].map(({ t, label }) => {
    const b = h('button', { type: 'button' }, label);
    b.addEventListener('click', () => { setThreshold(t); });
    presets.append(b);
    return { t, b };
  });

  function render(): void {
    const t = threshold();
    byId('threshold-value', HTMLOutputElement).value = t.toFixed(4);
    slider.setAttribute('aria-valuetext', t.toFixed(4));
    for (const p of presetButtons) p.b.setAttribute('aria-pressed', String(p.t === t));
    renderRates();
    if (!loaded || !current) return;
    try {
      verdict.replaceChildren(...explain(loaded, current, t));
    } catch (err) {
      verdict.replaceChildren(h('p', { class: 'bad' }, `The lookup failed: ${message(err)}`));
    }
  }

  function renderRates(): void {
    const i = slider.valueAsNumber;
    const cell = (r: RateRow, n: number) =>
      h('td', {}, percent(r[1]), h('small', {}, `${percent(r[2])} to ${percent(r[3])}`), h('small', {}, `${r[0].toLocaleString('en')} of ${n.toLocaleString('en')}`));
    const rows = data.sets.map((s) => {
      const r = guard.checked ? s.guarded : s.unguarded;
      return h('tr', { 'data-set': s.set }, h('th', { scope: 'row' }, setNames[s.set] ?? s.set), cell(at(r.hit, i), s.positives), cell(at(r.false_hit, i), s.negatives));
    });
    byId('rates', HTMLTableElement).replaceChildren(
      h('thead', {}, h('tr', {}, h('th', { scope: 'col' }, 'Pairs'), h('th', { scope: 'col' }, 'Rewordings served'), h('th', { scope: 'col' }, 'Different questions served a wrong answer'))),
      h('tbody', {}, ...rows),
    );
    const paws = at(data.sets, 0);
    const r = guard.checked ? paws.guarded : paws.unguarded;
    draw([
      { name: 'rewordings served', color: 'var(--series-1)', values: r.hit.map((x) => x[1]) },
      { name: 'wrongly served', color: 'var(--series-2)', values: r.false_hit.map((x) => x[1]) },
    ], i);
  }

  function show(pair: Pair): void {
    const [a, b] = markDifferences(pair.a, pair.b);
    byId('stored-text', HTMLParagraphElement).replaceChildren(...a);
    byId('sent-text', HTMLParagraphElement).replaceChildren(...b);
    current = { stored: { text: pair.a, vector: pair.vector_a }, sent: { text: pair.b, vector: pair.vector_b }, same: pair.same };
    render();
  }
  const selected = () => {
    const pair = data.pairs.find((p) => p.id === select.value);
    if (!pair) throw new Error(`no pair ${select.value}`);
    return pair;
  };

  for (const { set } of data.sets) {
    for (const same of [false, true]) {
      const group = h('optgroup', { label: `${setNames[set] ?? set}: ${same ? 'the same thing, reworded' : 'a different thing'}` });
      for (const p of data.pairs) {
        if (p.set === set && p.same === same) group.append(h('option', { value: p.id }, `${p.b.slice(0, 80).trim()}…`));
      }
      select.append(group);
    }
  }
  select.value = data.first;
  select.addEventListener('change', () => { show(selected()); });
  slider.addEventListener('input', render);
  guard.addEventListener('change', render);

  byId('curve-caption', HTMLElement).replaceChildren(
    h('span', { class: 'key miss' }), 'rewordings served ', h('span', { class: 'key hit' }), 'different sentences wrongly served. PAWS-Wiki, recorded.',
  );
  const { shipped, quoted } = data;
  byId('cache-note', HTMLParagraphElement).replaceChildren(
    ...provenance(data.source),
    ` These pairs were built to look alike, so ordinary traffic should be easier, but a cache holding many prompts has more chances to be wrong than these one-to-one comparisons. The calibrated threshold is the lowest whose false-hit rate stays under 1% at the top of its 95% interval, on both sets. This page uses all-MiniLM-L6-v2; the gateway ships ${shipped.model}, which at ${shipped.threshold} serves ${percent(shipped.hit.p)} of PAWS rewordings and ${percent(shipped.false_hit.p)} of the different ones. For scale, a published test of GPTCache at its cosine threshold of ${quoted.threshold} found that ${percent(quoted.precision, 0)} of its hits were correct (`,
    h('a', { href: quoted.url }, quoted.cite),
    '). That is quoted, on other data and by another measure, so the two cannot be compared directly.',
  );

  setThreshold(data.guess);
  show(selected());
  verdict.replaceChildren(h('p', {}, 'Starting the gateway…'));
  gateway.then(
    (g) => {
      loaded = g;
      render();
    },
    () => { verdict.replaceChildren(h('p', { class: 'bad' }, 'The gateway could not start in this browser. The recorded results below still apply.')); },
  );

  // Typed prompts and the ten-pair check share one model.
  let model: Promise<Embed> | null = null;
  const embedder = (status: HTMLElement): Promise<Embed> => {
    status.textContent = 'Getting the model ready…';
    model ??= (async () => {
      const { loadEmbedder } = await import('./embedder');
      return loadEmbedder(data.build.repo, data.build.bytes, (done, total) => {
        status.textContent = done < total ? `Downloading the model: ${megabytes(done)} of ${megabytes(total)}` : 'Starting the model…';
      });
    })().catch((err: unknown) => {
      model = null; // a dropped connection can be retried
      throw err;
    });
    return model;
  };
  const download = `This downloads the embedding model once (${megabytes(data.build.bytes)}, plus a ${megabytes(__RUNTIME_BYTES__)} runtime).`;
  byId('check-size', HTMLSpanElement).textContent = download;

  const own = byId('own', HTMLButtonElement);
  const form = byId('own-form', HTMLFormElement);
  const ownStatus = byId('embed-status', HTMLSpanElement);
  own.addEventListener('click', () => {
    const open = form.hidden;
    form.hidden = !open;
    byId('shown', HTMLDivElement).hidden = open;
    select.disabled = open;
    own.setAttribute('aria-expanded', String(open));
    own.textContent = open ? 'Back to the examples' : 'Write your own';
    if (open) {
      const pair = selected();
      byId('stored-own', HTMLTextAreaElement).value = pair.a;
      byId('sent-own', HTMLTextAreaElement).value = pair.b;
      ownStatus.textContent = model ? '' : download;
    } else {
      show(selected());
    }
  });
  const stale = () => {
    if (form.hidden) return;
    current = null;
    verdict.replaceChildren(h('p', {}, 'Press “Look it up” to embed the new text.'));
  };
  form.addEventListener('input', stale);
  form.addEventListener('submit', (e) => {
    e.preventDefault();
    const button = byId('embed', HTMLButtonElement);
    const texts = [byId('stored-own', HTMLTextAreaElement), byId('sent-own', HTMLTextAreaElement)] as const;
    void busy([button, own, ...texts], ownStatus, async () => {
      const embed = await embedder(ownStatus);
      const start = performance.now();
      const [stored, sent] = [texts[0].value, texts[1].value];
      current = { stored: { text: stored, vector: await embed(stored) }, sent: { text: sent, vector: await embed(sent) } };
      render();
      ownStatus.textContent = `Embedded both here in ${(performance.now() - start).toFixed(0)} ms.`;
    });
  });

  const check = byId('check', HTMLButtonElement);
  const checkStatus = byId('check-status', HTMLSpanElement);
  check.addEventListener('click', () => {
    void busy([check], checkStatus, async () => {
      const g = await gateway;
      const embed = await embedder(checkStatus);
      const table = byId('check-table', HTMLTableElement);
      const body = h('tbody');
      table.replaceChildren(h('thead', {}, h('tr', {}, ...['Pair', 'Recorded', 'Here', 'Difference', `Side of ${data.threshold}`].map((s) => h('th', { scope: 'col' }, s)))), body);
      table.hidden = false;
      const pairs = data.sets.flatMap(({ set }) => data.pairs.filter((p) => p.set === set).slice(0, checkPairs));
      let worst = 0;
      let moved = 0;
      for (const [i, p] of pairs.entries()) {
        checkStatus.textContent = `Embedding pair ${i + 1} of ${pairs.length}…`;
        const res = g.lookup({ stored: [{ text: p.a, vector: await embed(p.a) }], sent: { text: p.b, vector: await embed(p.b) }, threshold: data.threshold, match_numbers: false });
        const cos = at(res.nearest, 0).similarity;
        const changed = cos >= data.threshold !== p.cos >= data.threshold;
        worst = Math.max(worst, Math.abs(cos - p.cos));
        moved += changed ? 1 : 0;
        body.append(h('tr', { 'data-pair': p.id, 'data-cos': cos }, h('th', { scope: 'row' }, p.id), h('td', {}, p.cos.toFixed(6)), h('td', {}, cos.toFixed(6)), h('td', {}, (cos - p.cos).toFixed(6)), h('td', {}, changed ? 'changed' : 'same')));
      }
      const agrees = worst <= agreement;
      checkStatus.textContent = agrees
        ? `Largest difference ${worst.toFixed(6)}, within ${agreement}: the recorded rates apply here.`
        : `Largest difference ${worst.toFixed(6)}, over ${agreement}: this build gives other similarities on your machine, so the recorded rates may not apply here. ${moved} of ${pairs.length} pairs changed side.`;
    });
  });
}

async function busy(controls: (HTMLButtonElement | HTMLTextAreaElement)[], status: HTMLElement, work: () => Promise<void>): Promise<void> {
  for (const c of controls) c.disabled = true;
  status.classList.remove('error');
  try {
    await work();
  } catch (err) {
    status.classList.add('error');
    status.textContent = `That did not work: ${message(err)}`;
  } finally {
    for (const c of controls) c.disabled = false;
  }
}

const message = (err: unknown) => (err instanceof Error ? err.message : String(err));

function explain(gateway: Gateway, q: Question, threshold: number): Node[] {
  const matchNumbers = byId('guard', HTMLInputElement).checked;
  const res = gateway.lookup({ stored: [q.stored], sent: q.sent, threshold, match_numbers: matchNumbers });
  const near = at(res.nearest, 0);
  const hit = res.status !== 'miss';
  let headline = hit ? 'Hit: the stored answer is served' : 'Miss: the model is asked';
  let tone = '';
  if (q.same !== undefined) {
    const right = hit === q.same;
    tone = right ? 'good' : 'bad';
    if (hit) headline = q.same ? '✓ Hit, and rightly: it is the same thing reworded' : '✗ False hit: this is a different thing, and it gets the wrong answer';
    else headline = q.same ? '✗ Missed a rewording: the model is paid to answer again' : '✓ Miss, and rightly: the model is asked';
    if (!right && !hit) tone = '';
  }
  const reasons: string[] = [];
  if (res.status === 'hit-exact') {
    reasons.push('The text is identical, so the exact cache answers before any similarity is computed.');
  } else {
    reasons.push(`Similarity ${near.similarity.toFixed(6)} is ${near.similarity >= threshold ? 'at or above' : 'below'} ${threshold.toFixed(4)}.`);
  }
  const list = (n: string[]) => (n.length === 0 ? 'none' : n.join(', '));
  if (near.same_numbers) reasons.push(`The numbers agree (${list(near.numbers)}).`);
  else reasons.push(`The numbers differ (${list(near.numbers)} against ${list(res.numbers)})${matchNumbers ? ', which alone refuses a hit.' : ', but that check is off.'}`);
  return [
    h('p', { class: `headline ${tone}`, 'data-status': res.status, 'data-similarity': near.similarity }, headline),
    ...reasons.map((r) => h('p', {}, r)),
  ];
}
