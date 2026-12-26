// Junta em THIRD_PARTY.txt as licenças do que o esbuild embutiu em dist/extension.js.
import { readFileSync, readdirSync, writeFileSync } from 'node:fs';

const { inputs } = JSON.parse(readFileSync('dist/meta.json', 'utf8'));
const dirs = new Set(Object.keys(inputs).map((f) => f.match(/^.*node_modules\/(@[^/]+\/)?[^/]+/)?.[0]).filter(Boolean));
let out = '';
for (const dir of [...dirs].sort()) {
  const { name, version } = JSON.parse(readFileSync(`${dir}/package.json`, 'utf8'));
  const file = readdirSync(dir).find((f) => /^licen[cs]e/i.test(f));
  if (!file) throw new Error(`${name}: sem arquivo de licença`);
  out += `== ${name} ${version}\n${readFileSync(`${dir}/${file}`, 'utf8').trim()}\n\n`;
}
writeFileSync('THIRD_PARTY.txt', out);
