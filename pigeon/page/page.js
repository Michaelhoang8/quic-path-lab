const $ = (id) => document.getElementById(id);
const K = DATA.pieces, F = DATA.flights;
const share = (v) => (v > 0.9995 ? 'all' : v < 0.0005 ? 'none' : `${(v * 100).toFixed(v > 0.99 || v < 0.01 ? 1 : 0)}%`);
const NUMBERS = ['none', 'one', 'two', 'three', 'four', 'five', 'six', 'seven', 'eight', 'nine', 'ten'];
const word = (n) => NUMBERS[n] ?? String(n);
const big = (s) => s[0].toUpperCase() + s.slice(1);

let gone = new Set([2, 5, 9]), pieces = [], extra = [];
$('words').value = 'Meet me under the clock at noon. Bring the blue umbrella.';

/** Eight pieces the same length, filled up at the end with nothing. */
function tear(text) {
  const bytes = new TextEncoder().encode(text), size = Math.max(1, Math.ceil(bytes.length / K));
  return Array.from({ length: K }, (_, i) => { const p = new Uint8Array(size); p.set(bytes.subarray(i * size, (i + 1) * size)); return p; });
}
const readable = (bytes) => new TextDecoder().decode(bytes).replaceAll('\0', '').replaceAll('\ufffd', '·');
const safe = (s) => s.replace(/[&<>]/g, (c) => `&#${c.charCodeAt(0)};`);

const BIRD = `<g class="feather"><path d="M70 40q22-20 40-14-6 22-32 22Z" fill="#66789a"/><path d="M64 54 108 28" stroke="#2c1f3d" stroke-width="3" stroke-linecap="round"/><path d="M44 76q14-14 28-11-4 15-22 16Z" fill="#8d9bb8"/></g>`;
const bird = (slip, spare) => `<svg viewBox="-12 -14 142 128" aria-hidden="true">${BIRD}<g class="all"><path d="M10 50-12 40l3 20Z" fill="#4b5a78"/><path d="M4 50Q30 24 62 34q10-16 24-12 12 4 10 17-5 22-36 26Q28 70 4 50Z" fill="#66789a"/><path d="M72 30q8-9 18-8l-2 22q-10 6-18 1Z" fill="#2f8f7c"/><path d="M95 27l13 5-13 5Z" fill="#ffb347"/><circle cx="88" cy="29" r="4" fill="#fff"/><circle cx="89" cy="29" r="2.2" fill="#2c1f3d"/><path class="wing" d="M30 48Q34 6 62-10q8 26 0 60Z" fill="#8d9bb8" stroke="#4b5a78" stroke-width="3" stroke-linejoin="round"/><path d="M52 64v13M64 63v14" stroke="#ff6f5e" stroke-width="5" stroke-linecap="round"/><rect x="4" y="77" width="112" height="29" rx="4" fill="${spare ? '#ff6f5e' : '#fff'}"/><text class="slip" x="60" y="96" text-anchor="middle" ${slip.length > 13 ? 'textLength="104" lengthAdjust="spacingAndGlyphs"' : ''}>${safe(slip)}</text></g></svg>`;

function show() {
  const more = +$('spare').value, loss = +$('loss').value / 100;
  $('spareo').textContent = more ? big(word(more)) : 'None';
  $('losso').textContent = loss ? `${$('loss').value} in 100` : 'None';
  pieces = tear($('words').value);
  extra = more ? spares(pieces, more) : [];
  const all = [...pieces, ...extra];
  $('flock').innerHTML = all.map((p, i) => {
    const text = i < K ? readable(p) || ' ' : [...p.slice(0, 5)].map((v) => v.toString(16).padStart(2, '0')).join(' ');
    return `<button class="bird${gone.has(i) ? ' gone' : ''}" data-i="${i}" aria-pressed="${gone.has(i)}" aria-label="${i < K ? `Pigeon ${i + 1}, carrying “${safe(text)}”` : `Spare pigeon ${i - K + 1}`}. Lost?">${bird(text, i >= K)}</button>`;
  }).join('');
  const got = all.map((p, i) => (gone.has(i) ? null : p)), back = rebuild(got, K), lost = got.filter((p) => !p).length, holes = got.slice(0, K).filter((p) => !p).length;
  $('letter').innerHTML = pieces.map((p, i) => { const t = safe(readable(got[i] ?? back?.[i] ?? p)); return got[i] ? t : back ? `<mark>${t}</mark>` : `<s aria-label="missing">${t}</s>`; }).join('') || ' ';
  const whole = !lost ? 'They all made it.' : back && holes ? `${big(word(lost))} got lost, and it’s still all there. The yellow ${holes > 1 ? 'parts were' : 'part was'} worked out from the spares.` : back ? `${big(word(lost))} got lost, but ${lost > 1 ? 'they were only spares' : 'it was only a spare'}.` : `${big(word(lost))} got lost, with only ${word(more)} to spare. Nothing can bring those parts back.`;
  const odds = chance(K + more, more, loss);
  $('say').innerHTML = `${whole} ${loss ? `Losing ${$('loss').value} in 100, <b>${share(odds)}</b> of letters get there whole with ${more ? word(more) : 'nothing'} to spare${more ? `, and <b>${share(chance(K, 0, loss))}</b> without` : ''}.` : ''}`;
}
$('flock').addEventListener('click', (e) => { const b = e.target.closest('.bird'); if (!b) return; const i = +b.dataset.i; gone.has(i) ? gone.delete(i) : gone.add(i); show(); $('flock').children[i].focus({ preventScroll: true }); });
$('again').addEventListener('click', () => { gone = new Set(Array.from({ length: 16 }, (_, i) => i).filter(() => Math.random() < +$('loss').value / 100)); show(); });
for (const id of ['words', 'spare', 'loss']) $(id).addEventListener('input', show);

// ---- real packets ----
const WAYS = [['just send', 'Just send it', '#2c1f3d'], ['ask again', 'Ask again', '#0b7a8c'], ['send spares', 'Send spares', '#e0432f']];
const LOSSES = [...new Set(F.map((f) => f.loss))], FAR = [...new Set(F.map((f) => f.far))].sort((a, b) => a - b);
let losing = 0.05;
$('picks').innerHTML = LOSSES.map((l) => `<button data-l="${l}">${l * 100 === 1 ? '1' : l * 100} in 100 lost</button>`).join('');
function chart() {
  const x = (far) => 66 + ((far - 10) / 110) * 560, y = (v) => 390 - v * 350, of = (way, far) => { const f = F.find((r) => r.way === way && r.far === far && r.loss === losing); return f.inTime / f.said; };
  const ends = WAYS.map(([way, name, ink]) => ({ name, ink, at: y(of(way, 120)) })).sort((a, b) => a.at - b.at);
  ends.forEach((e, i) => { if (i) e.at = Math.max(e.at, ends[i - 1].at + 23); });
  $('chart').innerHTML = [0, 0.25, 0.5, 0.75, 1].map((v) => `<path d="M66 ${y(v)}H626" stroke="#2c1f3d" stroke-opacity=".2" stroke-width="2"/><text x="54" y="${y(v) + 6}" text-anchor="end">${v * 100}%</text>`).join('') +
    FAR.map((f) => `<text x="${x(f)}" y="418" text-anchor="middle">${f}</text>`).join('') + '<text x="346" y="446" text-anchor="middle">Thousandths of a second away</text>' +
    WAYS.map(([way, , ink]) => `<path d="M${FAR.map((f) => `${x(f).toFixed(1)} ${y(of(way, f)).toFixed(1)}`).join('L')}" fill="none" stroke="${ink}" stroke-width="7" stroke-linejoin="round"/>${FAR.map((f) => `<circle cx="${x(f)}" cy="${y(of(way, f))}" r="9" fill="${ink}"/>`).join('')}`).join('') +
    ends.map((e) => `<text x="642" y="${e.at + 6}" style="fill:${e.ink}">${e.name}</text>`).join('');
  $('chart').setAttribute('aria-label', `Words that got there in time, by how far away the other end is, losing ${losing * 100} in 100. ${WAYS.map(([way, name]) => `${name}: ${share(of(way, 25))} at 25, ${share(of(way, 80))} at 80`).join('. ')}.`);
  for (const b of $('picks').children) b.setAttribute('aria-pressed', +b.dataset.l === losing);
  const near = F.find((f) => f.way === 'ask again' && f.far === 25 && f.loss === losing);
  $('charttext').innerHTML = `These are ${Math.round(F.reduce((a, f) => a + f.sent, 0) / 1e5) / 10} million real packets, sent through a connection that loses some on purpose. It’s like a phone call: ${1000 / DATA.every} times a second there’s something to say, and it’s no use after ${DATA.deadline} thousandths of a second.<br><br>Up close, asking again works, and only costs ${Math.round((near.sent / (near.said * K) - 1) * 100) || 'about 1'}% extra. But a question has to go all the way back and the answer all the way over. From about 55 away there isn’t time. Spares are already on their way, so distance doesn’t matter. They cost ${Math.round((DATA.spares / K) * 100)}% extra every time.`;
}
$('picks').addEventListener('click', (e) => { if (e.target.dataset.l) { losing = +e.target.dataset.l; chart(); } });

// ---- the trick ----
const DOTS = [5, 8, 11, 14];
let dropped = new Set([1]);
function trick() {
  const x = (i) => 130 + i * 180, y = (v) => 360 - v * 21, left = DOTS.map((_, i) => i).filter((i) => !dropped.has(i));
  const ok = left.length >= 2;
  $('line').innerHTML = `<path d="M40 360H760" stroke="#2c1f3d" stroke-width="4"/>` + (ok ? `<path d="M${x(-0.5)} ${y(3.5)}L${x(3.45)} ${y(15.35)}" stroke="#ffd84d" stroke-width="12" stroke-linecap="round"/>` : left.length ? [2.2, 0.4, -1].map((m) => `<path d="M${x(-0.5)} ${y(DOTS[left[0]] + m * (-0.5 - left[0]))}L${x(3.45)} ${y(DOTS[left[0]] + m * (3.45 - left[0]))}" stroke="#ffd84d" stroke-width="7" stroke-dasharray="3 15" stroke-linecap="round"/>`).join('') : '') +
    DOTS.map((v, i) => `<g><text x="${x(i)}" y="390" text-anchor="middle">${i < 2 ? ['First', 'Second'][i] : 'Spare'}</text><circle data-i="${i}" tabindex="0" role="button" aria-pressed="${dropped.has(i)}" aria-label="${i < 2 ? ['First', 'Second'][i] : 'Spare'} dot, ${v}. Lost?" cx="${x(i)}" cy="${y(v)}" r="30" fill="${dropped.has(i) ? '#fff' : i < 2 ? '#2c1f3d' : '#ff6f5e'}" stroke="#2c1f3d" stroke-width="4"${dropped.has(i) ? ' stroke-dasharray="7 7"' : ''}/><text x="${x(i)}" y="${y(v) + 7}" text-anchor="middle" pointer-events="none" style="font-size:22px;fill:${!dropped.has(i) && i < 2 ? '#fff' : '#2c1f3d'}">${dropped.has(i) ? (ok ? v : '?') : v}</text></g>`).join('');
  $('linesay').innerHTML = `<b>${!ok ? 'Too few. Lots of lines go through one dot, so there’s no telling.' : dropped.size ? `${big(word(dropped.size))} gone, and you can still read off ${[...dropped].map((i) => DOTS[i]).join(' and ')}.` : 'All four made it. Try losing some.'}</b>`;
}
const drop = (e) => { const i = e.target.dataset?.i; if (i === undefined) return; dropped.has(+i) ? dropped.delete(+i) : dropped.add(+i); trick(); $('line').querySelector(`[data-i="${i}"]`).focus({ preventScroll: true }); };
$('line').addEventListener('click', drop);
$('line').addEventListener('keydown', (e) => { if (e.key === 'Enter' || e.key === ' ') { e.preventDefault(); drop(e); } });

$('how').textContent = `The chart comes from ${F.length} connections that talked for ${DATA.seconds} seconds each, over UDP on one computer. The distance and the losses were put on by a program in the middle. The further end asks for a missing packet as soon as a later one turns up, and keeps asking until it’s too late.`;
show();
chart();
trick();
