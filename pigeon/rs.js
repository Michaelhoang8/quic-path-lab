// Tear a message into pieces and add spares, so that any enough of them bring it back.
// The same sums as rs/rs.go: a Reed-Solomon erasure code over GF(256), polynomial 0x11d.

const EXP = new Uint8Array(510), LOG = new Uint8Array(256);
for (let i = 0, x = 1; i < 255; i++) {
  EXP[i] = EXP[i + 255] = x;
  LOG[x] = i;
  x <<= 1;
  if (x > 255) x ^= 0x11d;
}
const mul = (a, b) => (a && b ? EXP[LOG[a] + LOG[b]] : 0);

/** The matrix that undoes m. */
function turn(m) {
  const n = m.length, a = m.map((row, i) => [...row, ...Array.from({ length: n }, (_, j) => +(i === j))]);
  for (let c = 0; c < n; c++) {
    const p = a.findIndex((row, i) => i >= c && row[c]);
    if (p < 0) throw new Error('No way back');
    [a[c], a[p]] = [a[p], a[c]];
    const by = EXP[255 - LOG[a[c][c]]];
    a[c] = a[c].map((v) => mul(v, by));
    a.forEach((row, i) => { if (i !== c && row[c]) { const f = row[c]; a[i] = row.map((v, j) => v ^ mul(f, a[c][j])); } });
  }
  return a.map((row) => row.slice(n));
}

/** How much of each of the k pieces goes into each of the n sent. The first k rows leave the pieces alone. */
export function recipe(k, n) {
  const raw = Array.from({ length: n }, (_, r) => Array.from({ length: k }, (_, c) => (r ? EXP[((r - 1) * c) % 255] : +!c))), undo = turn(raw.slice(0, k));
  return raw.map((row) => undo[0].map((_, c) => row.reduce((sum, v, i) => sum ^ mul(v, undo[i][c]), 0)));
}

const mix = (row, pieces) => {
  const out = new Uint8Array(pieces[0].length);
  row.forEach((by, i) => { if (by) pieces[i].forEach((v, j) => { out[j] ^= mul(by, v); }); });
  return out;
};

export const spares = (pieces, extra) => recipe(pieces.length, pieces.length + extra).slice(pieces.length).map((row) => mix(row, pieces));

/** got: every piece by its number, with null where one never came. Null back if there aren't enough. */
export function rebuild(got, k) {
  if (got.slice(0, k).every(Boolean)) return got.slice(0, k);
  const here = got.flatMap((p, i) => (p ? [i] : [])).slice(0, k);
  if (here.length < k) return null;
  const all = recipe(k, got.length), undo = turn(here.map((i) => all[i])), have = here.map((i) => got[i]);
  return Array.from({ length: k }, (_, i) => got[i] ?? mix(undo[i], have));
}

/** The chance that no more than `spare` out of `sent` go missing. */
export function chance(sent, spare, loss) {
  let sum = 0;
  for (let gone = 0, ways = 1; gone <= spare; gone++) {
    sum += ways * loss ** gone * (1 - loss) ** (sent - gone);
    ways = (ways * (sent - gone)) / (gone + 1);
  }
  return sum;
}
