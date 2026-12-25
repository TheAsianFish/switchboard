// The shapes `switchboard eval site-data` writes (internal/sitedata).

export interface Source {
  commit: string;
  date: string;
  command: string;
  hardware: string;
  path: string;
}

/** Count, rate, and the rate's 95% Wilson interval. */
export type RateRow = [count: number, rate: number, low: number, high: number];

export interface Rates {
  hit: RateRow[];
  false_hit: RateRow[];
}

export interface Pair {
  set: string;
  id: string;
  a: string;
  b: string;
  same: boolean;
  cos: number;
  vector_a: string;
  vector_b: string;
}

interface Rate {
  k: number;
  n: number;
  p: number;
}

export interface CacheData {
  source: Source;
  build: { repo: string; file: string; bytes: number; runtime: string };
  threshold: number;
  guess: number;
  first: string;
  pairs: Pair[];
  thresholds: number[];
  sets: { set: string; positives: number; negatives: number; guarded: Rates; unguarded: Rates }[];
  shipped: { model: string; threshold: number; set: string; hit: Rate; false_hit: Rate };
  quoted: { precision: number; threshold: number; cite: string; url: string; read: string };
}

export interface RouterData {
  source: Source;
  embedding: string;
  models: string[];
  best: string;
  target: number;
  total: number;
  every: number;
  questions: {
    id: string;
    dataset: string;
    subject?: string;
    text: string;
    vector: string;
    answer: string;
    replies: { extracted: string; correct: boolean; cost: number }[];
  }[];
  frontier: {
    target: number;
    accuracy: number;
    accuracy_ci: [number, number];
    cost: number;
    line: number;
    share: Record<string, number>;
  }[];
  best_accuracy: number;
  best_cost: number;
  gain: number;
  gain_ci: [number, number];
}

export interface Stats {
  count: number;
  mean_ms: number;
  p50_ms: number;
  p99_ms: number;
}

export interface Run {
  stats: Stats;
  hits: number;
  ttft: string;
}

export interface TraceData {
  source: Source;
  rate: number;
  seconds: number;
  repeat: number;
  provider_first_token: string;
  off: Run;
  on: Run;
  again: Stats;
}

export interface OverheadData {
  source: Source;
  litellm: string;
  rate: string;
  high_rate: string;
  arms: {
    name: string;
    added: string;
    p50: string;
    p99: string;
    cpu_ms: string;
    at_high: string;
    saturated?: string;
    high_p50?: string;
  }[];
}

export async function load<T>(name: string): Promise<T> {
  const res = await fetch(`data/${name}.json`);
  if (!res.ok) throw new Error(`data/${name}.json: HTTP ${res.status}`);
  return (await res.json()) as T;
}
