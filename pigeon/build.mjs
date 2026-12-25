// Pack the page into one file that opens anywhere: node pigeon/build.mjs
import { readFileSync, writeFileSync } from 'node:fs';

const at = (name) => new URL(name, import.meta.url);
const text = (name) => readFileSync(at(name), 'utf8').replaceAll('\r\n', '\n');
const base64 = (name) => readFileSync(at(name)).toString('base64');

let page = text('page/source.html');
for (const [key, value] of Object.entries({
  '@@CUT@@': base64('page/Cut.woff2'),
  '@@TEXT@@': base64('page/Text500.woff2'),
  '@@BOLD@@': base64('page/Text800.woff2'),
  '@@DATA@@': JSON.stringify(JSON.parse(text('flights.json'))),
  '@@CODE@@': (text('rs.js') + text('page/page.js')).replace(/^export /gm, ''),
}))
  page = page.replace(key, () => value);
writeFileSync(at('index.html'), page);
