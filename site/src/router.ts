import type { RouterData } from './data';
import { at, byId, h, percent, provenance } from './dom';
import type { Gateway } from './gateway';

export function routerPanel(data: RouterData, gateway: Promise<Gateway>): void {
  const select = byId('question', HTMLSelectElement);
  const slider = byId('target', HTMLInputElement);
  const verdict = byId('route-verdict', HTMLParagraphElement);
  let loaded: Gateway | null = null;

  for (const q of data.questions) {
    select.append(h('option', { value: q.id }, `${q.dataset === 'gsm8k' ? 'Maths' : (q.subject ?? '').replaceAll('_', ' ')}: ${q.text.slice(0, 70).trim()}…`));
  }
  slider.max = String(data.frontier.length - 1);
  slider.valueAsNumber = data.frontier.findIndex((f) => f.target === data.target);

  function render(): void {
    const f = at(data.frontier, slider.valueAsNumber);
    const q = data.questions.find((x) => x.id === select.value);
    if (!q) return;
    byId('target-value', HTMLOutputElement).value = percent(f.target, 0) + (f.target === data.target ? ' (the gateway’s default)' : '');
    slider.setAttribute('aria-valuetext', percent(f.target, 0));
    byId('question-text', HTMLParagraphElement).textContent = q.text;
    byId('held-out', HTMLParagraphElement).textContent =
      `Over all ${data.total} questions, each routed by weights that never saw it, this target gives ${percent(f.accuracy)} right (95% interval ${percent(f.accuracy_ci[0])} to ${percent(f.accuracy_ci[1])}) at ${percent(f.cost / data.best_cost, 0)} of the compute of always asking ${data.best}, which gets ${percent(data.best_accuracy)}. Choosing between the smallest and largest model by coin flip at the same cost would give ${percent(f.line)}.`;
    if (!loaded) return;
    let res;
    try {
      res = loaded.route({ text: q.text, vector: q.vector, target: f.target });
    } catch (err) {
      verdict.textContent = `The router failed: ${err instanceof Error ? err.message : String(err)}`;
      return;
    }
    const most = Math.max(...q.replies.map((r) => r.cost));
    byId('route', HTMLTableElement).replaceChildren(
      h('thead', {}, h('tr', {}, ...['Model', 'Predicted chance it is right', '', 'Its recorded answer', 'Compute'].map((s) => h('th', { scope: 'col' }, s)))),
      h('tbody', {}, ...data.models.map((m, i) => {
        const p = at(res.probs, i);
        const r = at(q.replies, i);
        const bar = h('div', { class: 'bar' }, h('i', { style: `width:${percent(p)}` }), h('b', { style: `left:${percent(f.target)}`, title: `target ${percent(f.target, 0)}` }));
        return h('tr', { class: m === res.model ? 'chosen' : undefined, 'data-model': m },
          h('th', { scope: 'row' }, m), h('td', {}, percent(p, 0)), h('td', {}, bar),
          h('td', { class: r.correct ? 'good' : 'bad' }, `${r.correct ? '✓' : '✗'} ${r.extracted || 'no answer'}`), h('td', {}, percent(r.cost / most, 0)));
      })),
    );
    const reply = at(q.replies, data.models.indexOf(res.model));
    verdict.dataset.model = res.model;
    verdict.textContent = `Sent to ${res.model}, ${res.reason === 'target' ? 'the cheapest model that reaches the target' : 'the best model, because none reaches the target'}. Its recorded answer was ${reply.correct ? 'right' : `wrong (the right one is ${q.answer})`}.`;
  }
  select.addEventListener('change', render);
  slider.addEventListener('input', render);

  const points = (x: number) => `${x >= 0 ? '+' : '−'}${Math.abs(100 * x).toFixed(1)}`;
  byId('router-note', HTMLParagraphElement).replaceChildren(
    `Every ${data.every}th question of the eval set. The shipped weights were trained on that set, so a single question here flatters them; the sentence above is the fair measure. By that measure the router does not beat the coin flip: ${points(data.gain)} points at the default target (95% interval ${points(data.gain_ci[0])} to ${points(data.gain_ci[1])}). It is not offered for typed text because it reads ${data.embedding} embeddings, which this page does not run. Compute is estimated from each model’s size and token counts. `,
    ...provenance(data.source),
  );
  verdict.textContent = 'Starting the gateway…';
  render();
  gateway.then(
    (g) => {
      loaded = g;
      render();
    },
    () => { verdict.textContent = 'The gateway could not start in this browser.'; },
  );
}
