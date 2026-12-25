import { at, h, percent, svg } from './dom';

export interface Series {
  name: string;
  color: string;
  values: number[];
}

const W = 460;
const H = 270;
const box = { left: 44, right: 12, top: 12, bottom: 40 };

/**
 * Rates against the threshold, with a marker at the slider's position.
 * Returns a function that moves the marker and redraws the lines.
 */
export function curve(root: HTMLElement, xs: number[], xLabel: string, format: (x: number) => string) {
  const x0 = at(xs, 0);
  const x1 = at(xs, xs.length - 1);
  const px = (x: number) => box.left + ((x - x0) / (x1 - x0)) * (W - box.left - box.right);
  const py = (y: number) => box.top + (1 - y) * (H - box.top - box.bottom);
  const lines = svg('g');
  const cursor = svg('line', { y1: py(1), y2: py(0), stroke: 'var(--ink)', 'stroke-width': 1 });
  const dots = svg('g');
  const plot = svg('svg', { viewBox: `0 0 ${W} ${H}`, role: 'img', 'aria-label': `${xLabel}; the table beside it has the values at the slider` });
  for (const y of [0, 0.25, 0.5, 0.75, 1]) {
    plot.append(
      svg('line', { x1: box.left, x2: W - box.right, y1: py(y), y2: py(y), class: 'grid' }),
      svg('text', { x: box.left - 6, y: py(y) + 4, 'text-anchor': 'end' }, percent(y, 0)),
    );
  }
  for (let i = 0; i <= 5; i++) {
    const x = x0 + ((x1 - x0) * i) / 5;
    plot.append(svg('text', { x: px(x), y: H - box.bottom + 16, 'text-anchor': i === 5 ? 'end' : 'middle' }, x.toFixed(2)));
  }
  plot.append(svg('text', { x: (box.left + W - box.right) / 2, y: H - 6, 'text-anchor': 'middle' }, xLabel), lines, cursor, dots);
  const tip = h('div', { class: 'tip', hidden: true });
  root.replaceChildren(plot, tip);

  let shown: Series[] = [];
  plot.addEventListener('pointermove', (e) => {
    const r = plot.getBoundingClientRect();
    const share = (((e.clientX - r.left) / r.width) * W - box.left) / (W - box.left - box.right);
    const i = Math.round(Math.min(1, Math.max(0, share)) * (xs.length - 1));
    tip.replaceChildren(format(at(xs, i)), ...shown.map((s) => h('div', {}, `${s.name}: ${percent(at(s.values, i))}`)));
    tip.hidden = false;
    const left = (px(at(xs, i)) / W) * r.width;
    tip.style.left = `${Math.min(left + 10, r.width - tip.offsetWidth)}px`;
    tip.style.top = '8px';
  });
  plot.addEventListener('pointerleave', () => { tip.hidden = true; });

  return (series: Series[], index: number) => {
    shown = series;
    lines.replaceChildren(
      ...series.map((s) => svg('path', {
        d: s.values.map((y, i) => `${i === 0 ? 'M' : 'L'}${px(at(xs, i)).toFixed(1)},${py(y).toFixed(1)}`).join(''),
        fill: 'none', stroke: s.color, 'stroke-width': 2, 'stroke-linejoin': 'round',
      })),
    );
    const x = px(at(xs, index));
    cursor.setAttribute('x1', String(x));
    cursor.setAttribute('x2', String(x));
    dots.replaceChildren(
      ...series.map((s) => svg('circle', { cx: x, cy: py(at(s.values, index)), r: 4.5, fill: s.color, stroke: 'var(--bg)', 'stroke-width': 2 })),
    );
  };
}
