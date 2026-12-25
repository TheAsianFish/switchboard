import { at, h } from './dom';

/**
 * Splits both texts into words and marks those outside their longest common
 * subsequence, so the eye finds what differs.
 */
export function markDifferences(a: string, b: string): [Node[], Node[]] {
  const split = (s: string) => s.split(/(\s+)/).filter((w) => w !== '');
  const [x, y] = [split(a), split(b)];
  const width = y.length + 1;
  const len = new Uint16Array((x.length + 1) * width);
  const get = (i: number, j: number) => at(len as unknown as number[], i * width + j);
  for (let i = x.length - 1; i >= 0; i--) {
    for (let j = y.length - 1; j >= 0; j--) {
      len[i * width + j] = x[i] === y[j] ? get(i + 1, j + 1) + 1 : Math.max(get(i + 1, j), get(i, j + 1));
    }
  }
  const left: Node[] = [];
  const right: Node[] = [];
  const mark = (w: string) => (w.trim() === '' ? document.createTextNode(w) : h('mark', {}, w));
  let i = 0;
  let j = 0;
  while (i < x.length || j < y.length) {
    if (i < x.length && j < y.length && x[i] === y[j]) {
      left.push(document.createTextNode(at(x, i++)));
      right.push(document.createTextNode(at(y, j++)));
    } else if (j >= y.length || (i < x.length && get(i + 1, j) >= get(i, j + 1))) {
      left.push(mark(at(x, i++)));
    } else {
      right.push(mark(at(y, j++)));
    }
  }
  return [left, right];
}
