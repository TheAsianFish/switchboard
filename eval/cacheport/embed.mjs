// Embeds texts with one ONNX export of all-MiniLM-L6-v2 in one runtime,
// through transformers.js, the library a browser page would use.
//
//   node embed.mjs <cache dir> <fp32|fp16|int8> <wasm|native> <all|disabled>
//
// The last argument is ONNX Runtime's graph optimisation level. The first
// line on stdout describes the build. After that, every line on stdin is a
// JSON string and is answered by one line, {"tokens", "vector"}, the vector
// being base64 of little-endian float32. One text per call, as a browser
// sends them: int8's dynamic quantisation takes its range from the whole
// batch, so a text's vector would otherwise depend on its neighbours.
import { createHash } from 'node:crypto';
import { readFile } from 'node:fs/promises';
import { createRequire } from 'node:module';
import path from 'node:path';
import { createInterface } from 'node:readline';

const [dir, build, runtime, graph] = process.argv.slice(2);
const manifest = JSON.parse(await readFile(new URL('models.json', import.meta.url), 'utf8'));
const [file, pin] = Object.entries(manifest.files).find(([, f]) => f.build === build) ?? [];
if (!dir || !file || !['wasm', 'native'].includes(runtime) || !['all', 'disabled'].includes(graph)) {
  console.error('usage: node embed.mjs <cache dir> <fp32|fp16|int8> <wasm|native> <all|disabled>');
  process.exit(2);
}

const ort = await import(runtime === 'wasm' ? 'onnxruntime-web/wasm' : 'onnxruntime-node');
// transformers.js picks onnxruntime-node under Node; this symbol is its
// hook for another runtime. The web runtime takes the model's bytes where
// the native one takes a path, so both get the bytes.
globalThis[Symbol.for('onnxruntime')] = {
  ...ort,
  InferenceSession: {
    create: async (model, options) =>
      ort.InferenceSession.create(typeof model === 'string' ? await readFile(model) : model, options),
  },
};
const { env, pipeline } = await import('@huggingface/transformers');
env.allowRemoteModels = false;
env.localModelPath = dir;
if (runtime === 'wasm') {
  // One thread, which is what a page without cross-origin isolation gets,
  // and the .wasm file of the pinned package, not transformers.js's CDN.
  ort.env.wasm.numThreads = 1;
  ort.env.wasm.wasmPaths = undefined;
  env.useWasmCache = false;
}

const model = await readFile(path.join(dir, manifest.repo, file));
const sha256 = createHash('sha256').update(model).digest('hex');
if (sha256 !== pin.sha256) throw new Error(`${file}: sha256 ${sha256}, want ${pin.sha256}`);

const extract = await pipeline('feature-extraction', manifest.repo, {
  device: 'auto',
  dtype: pin.dtype,
  session_options: {
    executionProviders: [runtime === 'wasm' ? 'wasm' : 'cpu'],
    graphOptimizationLevel: graph,
    intraOpNumThreads: 1,
  },
});

const require = createRequire(import.meta.url);
const runtimePackage = runtime === 'wasm' ? 'onnxruntime-web' : 'onnxruntime-node';
const version = async (name) => {
  const entry = require.resolve(name);
  const root = entry.slice(0, entry.lastIndexOf(path.join('node_modules', name)) + path.join('node_modules', name).length);
  return JSON.parse(await readFile(path.join(root, 'package.json'), 'utf8')).version;
};
const print = (value) =>
  new Promise((resolve, reject) => {
    process.stdout.write(`${JSON.stringify(value)}\n`, (err) => (err ? reject(err) : resolve()));
  });

await print({
  repo: manifest.repo,
  revision: manifest.revision,
  file,
  sha256,
  bytes: model.length,
  runtime: `${runtimePackage} ${await version(runtimePackage)} (${runtime})`,
  library: `@huggingface/transformers ${await version('@huggingface/transformers')}`,
  node: process.version,
  threads: 1,
  graph_optimisation: graph,
});

for await (const line of createInterface({ input: process.stdin, crlfDelay: Infinity })) {
  const text = JSON.parse(line);
  // The pipeline cuts a text at the model's 512 tokens without saying so;
  // the caller checks the length before cutting.
  const tokens = extract.tokenizer.encode(text).length;
  const { data } = await extract(text, { pooling: 'mean', normalize: true });
  await print({ tokens, vector: Buffer.from(data.buffer, data.byteOffset, data.byteLength).toString('base64') });
}
