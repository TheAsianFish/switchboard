import type { Run, Stats, TraceData } from './data';
import { byId, h, percent, provenance } from './dom';

const hitBit = 0x8000;

/** One run's requests in schedule order: request k was due at k / rate. */
export interface Requests {
  ms: Float64Array;
  hit: Uint8Array;
}

export function decode(run: Run): Requests {
  const bytes = Uint8Array.from(atob(run.ttft), (c) => c.charCodeAt(0));
  const view = new DataView(bytes.buffer);
  const n = bytes.length / 2;
  const out = { ms: new Float64Array(n), hit: new Uint8Array(n) };
  for (let i = 0; i < n; i++) {
    const v = view.getUint16(2 * i, true);
    out.ms[i] = (v & ~hitBit) / 1000;
    out.hit[i] = v & hitBit ? 1 : 0;
  }
  return out;
}

/** Percentiles by nearest rank, as internal/bench computes them. */
export function summarise(ms: Float64Array): Stats {
  const sorted = ms.slice().sort();
  const n = sorted.length;
  const rank = (p: number) => sorted[Math.min(n, Math.max(1, Math.ceil((p / 100) * n - 1e-9))) - 1] ?? NaN;
  return { count: n, mean_ms: sorted.reduce((a, b) => a + b, 0) / n, p50_ms: rank(50), p99_ms: rank(99) };
}

const W = 460;
const H = 230;
const box = { left: 34, right: 8, top: 8, bottom: 34 };
const top = 30;

function scatter(root: HTMLElement, r: Requests, rate: number, seconds: number, label: string) {
  const canvas = h('canvas', { role: 'img', 'aria-label': `${label}: time to first token of every request; the table below has the figures` });
  const scale = Math.min(3, Math.max(1, window.devicePixelRatio));
  canvas.width = W * scale;
  canvas.height = H * scale;
  const tip = h('div', { class: 'tip', hidden: true });
  root.replaceChildren(canvas, tip);
  const ctx = canvas.getContext('2d');
  const px = (s: number) => box.left + (s / seconds) * (W - box.left - box.right);
  const py = (ms: number) => box.top + (1 - ms / top) * (H - box.top - box.bottom);

  canvas.addEventListener('pointermove', (e) => {
    const b = canvas.getBoundingClientRect();
    const s = Math.floor((((e.clientX - b.left) / b.width) * W - box.left) / (W - box.left - box.right) * seconds);
    const [from, to] = [s * rate, (s + 1) * rate];
    if (s < 0 || s >= seconds) {
      tip.hidden = true;
      return;
    }
    const st = summarise(r.ms.slice(from, to));
    const hits = r.hit.slice(from, to).reduce((a, x) => a + x, 0);
    tip.replaceChildren(`second ${s + 1}: ${st.count} requests, ${hits} from the cache`, h('div', {}, `mean ${st.mean_ms.toFixed(1)} ms, slowest hundredth ${st.p99_ms.toFixed(1)} ms`));
    tip.hidden = false;
    tip.style.left = `${Math.max(0, Math.min(e.clientX - b.left + 10, b.width - tip.offsetWidth))}px`;
    tip.style.top = '40px';
  });
  canvas.addEventListener('pointerleave', () => { tip.hidden = true; });

  return (count: number) => {
    if (!ctx) return;
    const css = getComputedStyle(document.documentElement);
    const colour = (name: string) => css.getPropertyValue(name).trim();
    ctx.setTransform(scale, 0, 0, scale, 0, 0);
    ctx.clearRect(0, 0, W, H);
    ctx.font = '12px system-ui, sans-serif';
    ctx.lineWidth = 1;
    ctx.strokeStyle = colour('--line');
    ctx.fillStyle = colour('--muted');
    ctx.textAlign = 'right';
    for (const y of [0, 10, 20, 30]) {
      ctx.beginPath();
      ctx.moveTo(box.left, py(y));
      ctx.lineTo(W - box.right, py(y));
      ctx.stroke();
      ctx.fillText(String(y), box.left - 6, py(y) + 4);
    }
    ctx.textAlign = 'center';
    for (const s of [0, seconds / 2]) ctx.fillText(String(s), px(s), H - 18);
    ctx.textAlign = 'right';
    ctx.fillText(String(seconds), px(seconds), H - 18);
    ctx.textAlign = 'center';
    ctx.fillText('ms to first token, by seconds into the run', W / 2, H - 3);
    ctx.globalAlpha = 0.45;
    for (const [hit, name] of [[0, '--series-1'], [1, '--series-2']] as const) {
      ctx.fillStyle = colour(name);
      for (let i = 0; i < count; i++) {
        if (r.hit[i] === hit) ctx.fillRect(px(i / rate) - 0.75, py(Math.min(top, r.ms[i] ?? 0)) - 0.75, 1.5, 1.5);
      }
    }
    ctx.globalAlpha = 1;
  };
}

export function tracePanel(data: TraceData): void {
  const [off, on] = [decode(data.off), decode(data.on)];
  const slider = byId('time', HTMLInputElement);
  const play = byId('play', HTMLButtonElement);
  slider.max = String(data.seconds);
  slider.valueAsNumber = data.seconds;
  const draw = [
    scatter(byId('trace-off', HTMLDivElement), off, data.rate, data.seconds, 'Cache off'),
    scatter(byId('trace-on', HTMLDivElement), on, data.rate, data.seconds, 'Cache on'),
  ];

  function render(): void {
    const s = slider.valueAsNumber;
    const count = Math.round(s * data.rate);
    byId('time-value', HTMLOutputElement).value = `${s.toFixed(1)} s`;
    for (const d of draw) d(count);
    const ms = (x: number) => (Number.isNaN(x) ? '–' : `${x.toFixed(2)} ms`);
    const row = (name: string, r: Requests) => {
      const st = summarise(r.ms.slice(0, count));
      const hits = r.hit.slice(0, count).reduce((a, x) => a + x, 0);
      return h('tr', { 'data-run': name }, h('th', { scope: 'row' }, name), h('td', {}, count.toLocaleString('en')), h('td', {}, count === 0 ? '–' : percent(hits / count)), h('td', {}, ms(st.mean_ms)), h('td', {}, ms(st.p50_ms)), h('td', {}, ms(st.p99_ms)));
    };
    byId('trace-table', HTMLTableElement).replaceChildren(
      h('thead', {}, h('tr', {}, ...['Time to first token', 'Requests so far', 'From the cache', 'Mean', 'Median', '99th percentile'].map((x) => h('th', { scope: 'col' }, x)))),
      h('tbody', {}, row('Cache off', off), row('Cache on', on)),
    );
  }

  let playing = 0;
  const stop = () => {
    cancelAnimationFrame(playing);
    playing = 0;
    play.textContent = 'Replay';
  };
  play.addEventListener('click', () => {
    if (playing !== 0) {
      stop();
      return;
    }
    if (slider.valueAsNumber >= data.seconds) slider.valueAsNumber = 0;
    // Six times real time: a minute of load in ten seconds.
    const from = slider.valueAsNumber;
    const start = performance.now();
    play.textContent = 'Pause';
    const step = (now: number) => {
      slider.valueAsNumber = Math.min(data.seconds, from + (6 * Math.max(0, now - start)) / 1000);
      render();
      if (slider.valueAsNumber >= data.seconds) stop();
      else playing = requestAnimationFrame(step);
    };
    playing = requestAnimationFrame(step);
  });
  slider.addEventListener('input', () => {
    stop();
    render();
  });
  matchMedia('(prefers-color-scheme: dark)').addEventListener('change', render);

  byId('trace-intro', HTMLParagraphElement).textContent =
    `${data.rate} requests per second for ${data.seconds} seconds, ${percent(data.repeat, 0)} of them drawn from a small pool of repeated prompts, sent twice through one gateway: the same prompts at the same moments, with the exact-match cache off, then on. The provider is a stand-in that answers after ${data.provider_first_token}. The replay runs at six times real time.`;
  const d = (a: number, b: number) => `${b >= a ? '+' : '−'}${Math.abs(b - a).toFixed(2)} ms`;
  byId('trace-reading', HTMLParagraphElement).textContent =
    `The cache answers ${percent(data.on.hits / data.on.stats.count)} of requests in about a millisecond and moves the mean by ${d(data.off.stats.mean_ms, data.on.stats.mean_ms)}. The 99th percentile moves by ${d(data.off.stats.p99_ms, data.on.stats.p99_ms)} (between two runs with the cache off it moved by ${d(data.off.stats.p99_ms, data.again.p99_ms)}): the slowest hundredth of requests are misses either way. A cache cuts the average, not the tail.`;
  byId('trace-note', HTMLParagraphElement).replaceChildren(...provenance(data.source));
  render();
}
