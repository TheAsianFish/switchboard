// The embedding model, downloaded only when someone types a prompt. Same
// file, library and wasm runtime as eval/cacheport/embed.mjs, which
// measured the threshold; one text per call and one thread, as there.
import { env as ort } from 'onnxruntime-web/wasm';
import runtimeURL from 'onnxruntime-web/ort-wasm-simd-threaded.wasm?url';
import { env, pipeline } from '@huggingface/transformers';

export type Embed = (text: string) => Promise<string>;

const modelFile = 'onnx/model_fp16.onnx';
const files = ['config.json', 'tokenizer_config.json', 'tokenizer.json'];

async function download(url: string, progress?: (loaded: number) => void): Promise<Blob> {
  const name = url.slice(url.lastIndexOf('/') + 1);
  let res: Response;
  try {
    res = await fetch(url);
  } catch {
    throw new Error(`${name} could not be downloaded; try again`);
  }
  if (!res.ok || !res.body) throw new Error(`${name} could not be downloaded (HTTP ${res.status}); try again`);
  let loaded = 0;
  const counted = res.body.pipeThrough(new TransformStream<Uint8Array<ArrayBuffer>, Uint8Array<ArrayBuffer>>({
    transform(chunk, out) {
      loaded += chunk.byteLength;
      progress?.(loaded);
      out.enqueue(chunk);
    },
  }));
  try {
    return await new Response(counted).blob();
  } catch {
    throw new Error(`the download of ${name} was cut off; try again`);
  }
}

export async function loadEmbedder(repo: string, bytes: number, progress: (loaded: number, total: number) => void): Promise<Embed> {
  // Everything is downloaded before the library starts. It asks for a file
  // to see whether it exists, drops the reply and asks again: twice 45 MB,
  // which Chromium can fail. And it takes any status but 404 for a model;
  // after one failed start the runtime refuses every later one, so a retry
  // would need a reload.
  const base = new URL(`model/${repo}/`, document.baseURI).href;
  const runtimeAt = new URL(runtimeURL, document.baseURI).href;
  // The model comes last: its progress must not write over an error.
  const [runtime, ...blobs] = await Promise.all([download(runtimeAt), ...files.map((f) => download(base + f))]);
  const model = await download(base + modelFile, (n) => { progress(n, bytes); });
  // The size is the measured build's: a compressed reply's length is not.
  if (model.size !== bytes) throw new Error(`the model has ${model.size} bytes, not ${bytes}`);
  const local = new Map([...files.map((f, i) => [base + f, blobs[i]] as const), [base + modelFile, model]]);

  ort.wasm.numThreads = 1;
  ort.wasm.wasmBinary = await runtime.arrayBuffer();
  // Unused beside the binary, but without it the library points at a CDN.
  ort.wasm.wasmPaths = { wasm: runtimeAt };
  env.allowRemoteModels = false;
  env.allowLocalModels = true;
  // A path: the library takes a full URL for a remote model and refuses it.
  env.localModelPath = new URL('model/', document.baseURI).pathname;
  env.useWasmCache = false;
  env.useBrowserCache = false; // the HTTP cache is enough, and revalidates
  env.fetch = (input: RequestInfo | URL): Promise<Response> => {
    const blob = local.get(input instanceof Request ? input.url : new URL(input, document.baseURI).href);
    return Promise.resolve(blob ? new Response(blob, { headers: { 'content-length': String(blob.size) } }) : new Response(null, { status: 404 }));
  };
  const extract = await pipeline('feature-extraction', repo, {
    device: 'wasm',
    dtype: 'fp16',
    session_options: { graphOptimizationLevel: 'all' },
  });
  env.fetch = fetch; // drops the downloaded copies
  return async (text) => {
    // The pipeline would cut a long text without saying so. The gateway
    // refuses it (embed.ErrTooLong) and keeps to exact matches.
    const tokens = extract.tokenizer.encode(text).length;
    const limit = 512;
    if (tokens > limit) throw new Error(`that prompt has ${tokens} tokens; the model reads ${limit}`);
    const output = await extract(text, { pooling: 'mean', normalize: true });
    const vector = output.data as Float32Array;
    return btoa(String.fromCharCode(...new Uint8Array(vector.buffer, vector.byteOffset, vector.byteLength)));
  };
}
