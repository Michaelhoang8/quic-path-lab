import test from 'node:test';
import assert from 'node:assert/strict';
import { execFileSync } from 'node:child_process';
import { readFileSync } from 'node:fs';
import { chance, rebuild, recipe, spares } from './rs.js';

const read = (name) => readFileSync(new URL(name, import.meta.url), 'utf8');
const hex = (s) => Uint8Array.from(Buffer.from(s, 'hex'));
const same = JSON.parse(read('same.json')), { flights, pieces: K, spares: M } = JSON.parse(read('flights.json'));

test('the spares are the same as another library makes', () => {
  assert.ok(same.length > 3);
  for (const { pieces, spares: theirs } of same)
    assert.deepEqual(spares(pieces.map(hex), theirs.length), theirs.map(hex));
});

test('every way of losing up to four of twelve comes back', () => {
  const pieces = same.find((s) => s.pieces.length === 8).pieces.map(hex), all = [...pieces, ...spares(pieces, 4)];
  let ways = 0;
  for (let lost = 0; lost < 4096; lost++) {
    const got = all.map((p, i) => ((lost >> i) & 1 ? null : p)), back = rebuild(got, 8), gone = got.filter((p) => !p).length, holes = got.slice(0, 8).filter((p) => !p).length;
    if (gone <= 4) { assert.deepEqual(back, pieces); ways++; }
    else if (holes) assert.equal(back, null);
  }
  assert.equal(ways, 1 + 12 + 66 + 220 + 495);
});

test('the pieces themselves go untouched', () => {
  recipe(5, 9).slice(0, 5).forEach((row, i) => row.forEach((v, j) => assert.equal(v, +(i === j))));
});

test('the chance is the same as adding up every way it could go', () => {
  for (const [sent, spare, loss] of [[8, 0, 0.2], [12, 4, 0.2], [10, 3, 0.05], [9, 8, 0.5]]) {
    let sum = 0;
    for (let lost = 0; lost < 2 ** sent; lost++) {
      const gone = lost.toString(2).replaceAll('0', '').length;
      if (gone <= spare) sum += loss ** gone * (1 - loss) ** (sent - gone);
    }
    assert.ok(Math.abs(chance(sent, spare, loss) - sum) < 1e-12);
  }
});

test('real packets came out close to the sums', () => {
  assert.equal(flights.length, 4 * 6 * 3);
  for (const f of flights) {
    assert.equal(f.inTime + f.late + f.never, f.said);
    assert.ok(Math.abs(f.lost / f.sent - f.loss) < 0.01, `lost ${f.lost / f.sent} not ${f.loss}`);
    if (f.way === 'ask again') continue;
    const spare = f.way === 'send spares' ? M : 0, p = chance(K + spare, spare, f.loss);
    assert.equal(f.sent, f.said * (K + spare));
    // Allow what luck would do, and a little for a busy computer.
    assert.ok(Math.abs(f.inTime / f.said - p) < 4.5 * Math.sqrt((p * (1 - p)) / f.said) + 0.004, `${f.way} ${f.far} ${f.loss}: ${f.inTime / f.said} not ${p}`);
  }
});

test('what the page says about distance is what was measured', () => {
  const of = (way, far, loss) => { const f = flights.find((r) => r.way === way && r.far === far && r.loss === loss); return f.inTime / f.said; };
  for (const loss of [0.05, 0.1, 0.2]) {
    assert.ok(of('ask again', 10, loss) > 0.94);
    for (const far of [55, 80, 120]) {
      assert.ok(Math.abs(of('ask again', far, loss) - of('just send', far, loss)) < 0.04);
      assert.ok(of('send spares', far, loss) > of('ask again', far, loss) + 0.25);
    }
  }
});

test('the committed page is current', () => {
  const before = read('index.html');
  execFileSync(process.execPath, [new URL('build.mjs', import.meta.url).pathname.replace(/^\/([A-Z]:)/, '$1')]);
  assert.equal(read('index.html'), before);
  assert.ok(!/@@[A-Z]+@@|https?:\/\/(?!www\.w3\.org)/.test(before));
});
