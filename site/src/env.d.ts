/** Sizes of the shipped files, read from disk at build time. */
declare const __GATEWAY_BYTES__: number;
declare const __RUNTIME_BYTES__: number;

/** Go's wasm_exec.js, copied from the toolchain that built gateway.wasm. */
declare class Go {
  importObject: WebAssembly.Imports;
  run(instance: WebAssembly.Instance): Promise<void>;
}
