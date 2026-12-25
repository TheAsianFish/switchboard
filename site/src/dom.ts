type Child = Node | string | null | undefined;
type Attrs = Record<string, string | number | boolean | undefined>;

function fill<T extends Element>(el: T, attrs: Attrs, children: Child[]): T {
  for (const [k, v] of Object.entries(attrs)) {
    if (v === undefined || v === false) continue;
    el.setAttribute(k, v === true ? '' : String(v));
  }
  for (const c of children) if (c !== null && c !== undefined) el.append(c);
  return el;
}

export function h<K extends keyof HTMLElementTagNameMap>(tag: K, attrs: Attrs = {}, ...children: Child[]): HTMLElementTagNameMap[K] {
  return fill(document.createElement(tag), attrs, children);
}

export function svg<K extends keyof SVGElementTagNameMap>(tag: K, attrs: Attrs = {}, ...children: Child[]): SVGElementTagNameMap[K] {
  return fill(document.createElementNS('http://www.w3.org/2000/svg', tag), attrs, children);
}

export function byId<T extends HTMLElement>(id: string, type: new () => T): T {
  const el = document.getElementById(id);
  if (!(el instanceof type)) throw new Error(`#${id} is not a ${type.name}`);
  return el;
}

export function at<T>(xs: readonly T[], i: number): T {
  const x = xs[i];
  if (x === undefined) throw new Error(`no item ${i} of ${xs.length}`);
  return x;
}

export const percent = (p: number, digits = 1): string => `${(100 * p).toFixed(digits)}%`;
export const megabytes = (bytes: number): string => `${(bytes / 1e6).toFixed(1)} MB`;

/** Where a panel's numbers were measured. */
export function provenance(s: { commit: string; date: string; command: string; hardware: string; path: string }): (Node | string)[] {
  return [
    `Recorded ${s.date} by `, h('code', {}, s.command), ` at commit ${s.commit}, on ${s.hardware}. Raw files: `,
    h('a', { href: `https://github.com/TheAsianFish/switchboard/tree/main/${s.path}` }, s.path), '.',
  ];
}
