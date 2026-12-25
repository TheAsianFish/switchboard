// The embedding model, downloaded only when someone types a prompt. Same
// file, library and wasm runtime as eval/cacheport/embed.mjs, which
// measured the threshold; one text per call and one thread, as there.
import { env as ort } from 'onnxruntime-web/wasm';
import runtimeURL from 'onnxruntime-web/ort-wasm-simd-threaded.wasm?url';
import { env, pipeline } from '@huggingface/transformers';

export type Embed = (text: string) => Promise<string>;

/**
 * A fetch that downloads each file once. The library asks for a file to see
 * whether it exists, drops the reply and asks again: twice 45 MB, and
 * Chromium can fail the second request while the first is still being
 * written to its cache.
 */
function fetchOnce(total: number, progress: (loaded: number, total: number) => void) {
  const files = new Map<string, Promise<Blob | number>>();
  const download = async (url: string): Promise<Blob | number> => {
    const res = await fetch(url);
    if (!res.ok || !res.body) return res.status;
    if (!url.endsWith('.onnx')) return res.blob();
    // The size is the measured build's: a compressed reply's length is not.
    let loaded = 0;
    const counted = res.body.pipeThrough(new TransformStream<Uint8Array<ArrayBuffer>, Uint8Array<ArrayBuffer>>({
      transform(chunk, out) {
        loaded += chunk.byteLength;
        progress(loaded, total);
        out.enqueue(chunk);
      },
    }));
    const blob = await new Response(counted).blob();
    if (blob.size !== total) throw new Error(`the model has ${blob.size} bytes, not ${total}`);
    return blob;
  };
  return async (input: RequestInfo | URL): Promise<Response> => {
    const url = input instanceof Request ? input.url : new URL(input, document.baseURI).href;
    const file = files.get(url) ?? download(url);
    files.set(url, file);
    const body = await file;
    if (typeof body === 'number') return new Response(null, { status: body });
    return new Response(body, { headers: { 'content-length': String(body.size) } });
  };
}

export async function loadEmbedder(repo: string, bytes: number, progress: (loaded: number, total: number) => void): Promise<Embed> {
  ort.wasm.numThreads = 1;
  ort.wasm.wasmPaths = { wasm: new URL(runtimeURL, document.baseURI).href };
  env.allowRemoteModels = false;
  env.allowLocalModels = true;
  // A path: the library takes a full URL for a remote model and refuses it.
  env.localModelPath = new URL('model/', document.baseURI).pathname;
  env.useWasmCache = false;
  env.useBrowserCache = false; // the HTTP cache is enough, and revalidates
  env.fetch = fetchOnce(bytes, progress);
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
