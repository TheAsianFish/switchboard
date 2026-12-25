import type { OverheadData } from './data';
import { byId, h, provenance } from './dom';

export function overheadPanel(data: OverheadData): void {
  byId('tiles', HTMLDivElement).replaceChildren(
    ...data.arms.map((a) => h('div', { class: 'tile' }, h('strong', {}, `${a.added} ms`), `${a.name}, median added to a direct call at ${data.rate} non-streaming requests per second`)),
  );
  const head = ['Gateway', 'Median added, ms', '99th percentile added, ms', 'CPU per request, ms', `Completed at ${data.high_rate} per second`];
  byId('overhead', HTMLTableElement).replaceChildren(
    h('thead', {}, h('tr', {}, ...head.map((x) => h('th', { scope: 'col' }, x)))),
    h('tbody', {}, ...data.arms.map((a) => h('tr', {}, h('th', { scope: 'row' }, a.name), h('td', {}, a.p50), h('td', {}, a.p99), h('td', {}, a.cpu_ms), h('td', {}, a.at_high, a.saturated ? h('small', {}, 'overloaded') : null)))),
  );
  byId('overhead-note', HTMLParagraphElement).replaceChildren(
    `LiteLLM ${data.litellm}, the widely used Python proxy, and Switchboard ran in turn on the same two CPUs, with the same load of non-streaming requests and the same stand-in provider. Brackets are 95% intervals. Every feature was off in both, so this prices forwarding a request and nothing else: not LiteLLM’s hundred-odd providers, spend tracking or UI, nor Switchboard’s limits and cache. One version, one machine, not tuned by LiteLLM’s maintainers; it scales by adding workers. A real model takes seconds, which hides either number until the gateway runs out of CPU. `,
    ...provenance(data.source),
  );
}
