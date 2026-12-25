import { statSync } from 'node:fs';
import { createRequire } from 'node:module';
import { defineConfig } from 'vite';

const require = createRequire(import.meta.url);
const ortWasm = require.resolve('onnxruntime-web/ort-wasm-simd-threaded.wasm');

export default defineConfig({
  // Relative, so the page works under /switchboard/ and at a server's root.
  base: './',
  resolve: {
    alias: {
      // transformers.js imports the WebGPU build. The page's threshold was
      // calibrated on the wasm one, which is also half the size.
      'onnxruntime-web/webgpu': 'onnxruntime-web/wasm',
    },
  },
  define: {
    __GATEWAY_BYTES__: statSync(new URL('public/gateway.wasm', import.meta.url)).size,
    __RUNTIME_BYTES__: statSync(ortWasm).size,
  },
  build: { target: 'es2022', chunkSizeWarningLimit: 1000 },
});
