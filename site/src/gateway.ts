// The gateway's Go code, compiled to WebAssembly: cache.Lookup and
// router.Route behind two functions that take and return JSON.

export interface Prompt {
  text: string;
  /** base64 of little-endian float32. */
  vector: string;
}

export interface CacheResult {
  status: 'miss' | 'hit-exact' | 'hit-semantic';
  served?: string;
  nearest: { prompt: string; similarity: number; numbers: string[]; same_numbers: boolean }[];
  numbers: string[];
}

export interface RouteResult {
  model: string;
  reason: string;
  probs: number[];
}

interface Exports {
  lookup: (request: string) => string;
  route: (request: string) => string;
}

declare global {
  var switchboard: Exports | undefined;
}

export interface Gateway {
  lookup(request: { stored: Prompt[]; sent: Prompt; threshold: number; match_numbers: boolean }): CacheResult;
  route(request: Prompt & { target: number }): RouteResult;
}

function call(f: (request: string) => string, request: unknown): unknown {
  const reply: unknown = JSON.parse(f(JSON.stringify(request)));
  if (typeof reply === 'object' && reply !== null && 'error' in reply) throw new Error(String(reply.error));
  return reply;
}

export async function startGateway(): Promise<Gateway> {
  await new Promise<void>((resolve, reject) => {
    const script = document.createElement('script');
    script.src = 'wasm_exec.js';
    script.onload = () => { resolve(); };
    script.onerror = () => { reject(new Error('wasm_exec.js did not load')); };
    document.head.append(script);
  });
  const go = new Go();
  const { instance } = await WebAssembly.instantiateStreaming(fetch('gateway.wasm'), go.importObject);
  // run resolves when the Go program ends, which it does not; the exports
  // are set before it first yields.
  void go.run(instance);
  const exports = globalThis.switchboard;
  if (!exports) throw new Error('the gateway did not start');
  return {
    lookup: (request) => call(exports.lookup, request) as CacheResult,
    route: (request) => call(exports.route, request) as RouteResult,
  };
}
