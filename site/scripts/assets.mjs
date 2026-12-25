// Puts the files the page needs beside its own code into public/: the model
// at eval/cacheport's pinned revision, checked against its sha256, and
// nothing else of that directory's 160 MB. The Go side (gateway.wasm,
// wasm_exec.js) is copied by `make site`.
import { copyFile, mkdir, readFile } from 'node:fs/promises';
import path from 'node:path';

const root = path.resolve(import.meta.dirname, '..');
const port = path.join(root, '../eval/cacheport');
const manifest = JSON.parse(await readFile(path.join(port, 'models.json'), 'utf8'));
const { build } = JSON.parse(await readFile(path.join(root, 'public/data/cache.json'), 'utf8'));

const pinned = manifest.files[build.file];
if (manifest.repo !== build.repo || manifest.revision !== build.revision || pinned?.sha256 !== build.sha256) {
  throw new Error(`${build.file}: eval/cacheport/models.json no longer pins the build M14 measured`);
}
for (const [name, file] of Object.entries(manifest.files)) {
  if (file.build && name !== build.file) continue;
  const to = path.join(root, 'public/model', manifest.repo, name);
  await mkdir(path.dirname(to), { recursive: true });
  await copyFile(path.join(port, 'models', manifest.repo, name), to);
}
