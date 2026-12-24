// Downloads the pinned model files into a cache directory and checks every
// file against its sha256, whether it was downloaded now or before.
//
//   node fetch.mjs <cache dir>
import { createHash } from 'node:crypto';
import { mkdir, readFile, rename, writeFile } from 'node:fs/promises';
import path from 'node:path';

const [dir] = process.argv.slice(2);
if (!dir) {
  console.error('usage: node fetch.mjs <cache dir>');
  process.exit(2);
}
const manifest = JSON.parse(await readFile(new URL('models.json', import.meta.url), 'utf8'));
const sha256 = (bytes) => createHash('sha256').update(bytes).digest('hex');

async function fetchFile(name, want) {
  const target = path.join(dir, manifest.repo, name);
  const cached = await readFile(target).catch(() => null);
  if (cached && sha256(cached) === want) return `${name}: cached`;
  const url = `https://huggingface.co/${manifest.repo}/resolve/${manifest.revision}/${name}`;
  const res = await fetch(url);
  if (!res.ok) throw new Error(`${url}: HTTP ${res.status}`);
  const bytes = Buffer.from(await res.arrayBuffer());
  const got = sha256(bytes);
  if (got !== want) throw new Error(`${url}: sha256 ${got}, want ${want}`);
  await mkdir(path.dirname(target), { recursive: true });
  await writeFile(`${target}.partial`, bytes);
  await rename(`${target}.partial`, target);
  return `${name}: ${bytes.length} bytes`;
}

const lines = await Promise.all(Object.entries(manifest.files).map(([name, f]) => fetchFile(name, f.sha256)));
console.error(lines.join('\n'));
