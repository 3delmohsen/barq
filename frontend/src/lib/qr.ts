// A QR code for one short address. Only what that needs: bytes, version 4,
// error correction L. It holds up to 78 characters in 33 x 33 squares.

const N = 33, DATA = 80, CHECK = 20;

const EXP: number[] = [], LOG: number[] = [];
for (let i = 0, x = 1; i < 255; i++) {
  EXP[i] = EXP[i + 255] = x;
  LOG[x] = i;
  x = x & 128 ? (x << 1) ^ 0x11d : x << 1;
}
const mul = (a: number, b: number) => (a && b ? EXP[LOG[a] + LOG[b]] : 0);

function checksum(data: number[]): number[] {
  let gen = [1];
  for (let i = 0; i < CHECK; i++) {
    const next = Array(gen.length + 1).fill(0);
    gen.forEach((g, k) => { next[k] ^= g; next[k + 1] ^= mul(g, EXP[i]); });
    gen = next;
  }
  const rest = [...data, ...Array(CHECK).fill(0)];
  for (let i = 0; i < data.length; i++) {
    const f = rest[i];
    if (f) gen.forEach((g, k) => { rest[i + k] ^= mul(g, f); });
  }
  return rest.slice(data.length);
}

const MASKS: ((r: number, c: number) => boolean)[] = [
  (r, c) => (r + c) % 2 === 0, (r) => r % 2 === 0, (_, c) => c % 3 === 0, (r, c) => (r + c) % 3 === 0,
  (r, c) => ((r >> 1) + Math.floor(c / 3)) % 2 === 0, (r, c) => ((r * c) % 2) + ((r * c) % 3) === 0,
  (r, c) => (((r * c) % 2) + ((r * c) % 3)) % 2 === 0, (r, c) => (((r + c) % 2) + ((r * c) % 3)) % 2 === 0,
];

/** Rows of dark (true) and light squares, or null when the text is too long. */
export function qr(text: string): boolean[][] | null {
  const bytes = [...new TextEncoder().encode(text)];
  if (bytes.length > DATA - 2) return null;
  const bits: number[] = [];
  const put = (v: number, n: number) => { for (let i = n - 1; i >= 0; i--) bits.push((v >> i) & 1); };
  put(4, 4);
  put(bytes.length, 8);
  for (const b of bytes) put(b, 8);
  put(0, 4);
  const words: number[] = [];
  for (let i = 0; i < bits.length; i += 8) words.push(parseInt(bits.slice(i, i + 8).join(''), 2));
  for (let pad = 0xec; words.length < DATA; pad ^= 0xec ^ 0x11) words.push(pad);
  words.push(...checksum(words));

  const dark: (boolean | undefined)[][] = Array.from({ length: N }, () => Array(N).fill(undefined));
  const eye = (r: number, c: number) => {
    for (let y = -1; y <= 7; y++) for (let x = -1; x <= 7; x++) {
      if (r + y < 0 || c + x < 0 || r + y >= N || c + x >= N) continue;
      const ring = Math.max(Math.abs(y - 3), Math.abs(x - 3));
      dark[r + y][c + x] = ring !== 2 && ring <= 3;
    }
  };
  eye(0, 0); eye(0, N - 7); eye(N - 7, 0);
  for (let i = 8; i < N - 8; i++) dark[6][i] = dark[i][6] = i % 2 === 0;
  for (let y = -2; y <= 2; y++) for (let x = -2; x <= 2; x++) dark[26 + y][26 + x] = Math.max(Math.abs(y), Math.abs(x)) !== 1;

  const format = (mask: number, to: (boolean | undefined)[][]) => {
    let v = ((1 << 3) | mask) << 10; // 01 = level L
    for (let i = 14; i >= 10; i--) if ((v >> i) & 1) v ^= 0x537 << (i - 10);
    v = (((((1 << 3) | mask) << 10) | v) ^ 0x5412);
    for (let i = 0; i < 15; i++) {
      const on = ((v >> i) & 1) === 1;
      // Down the left eye, and along it; the second copy sits at the others.
      if (i < 6) to[i][8] = on; else if (i < 8) to[i + 1][8] = on; else to[N - 15 + i][8] = on;
      if (i < 8) to[8][N - 1 - i] = on; else if (i === 8) to[8][7] = on; else to[8][14 - i] = on;
    }
    to[N - 8][8] = true;
  };
  format(0, dark); // keeps these squares free

  const spots: [number, number][] = [];
  for (let right = N - 1, up = true; right > 0; right -= 2, up = !up) {
    if (right === 6) right--;
    for (let i = 0; i < N; i++) for (const c of [right, right - 1]) {
      const r = up ? N - 1 - i : i;
      if (dark[r][c] === undefined) spots.push([r, c]);
    }
  }
  let best: boolean[][] | null = null, least = Infinity;
  MASKS.forEach((flip, m) => {
    const out = dark.map((row) => [...row]);
    spots.forEach(([r, c], i) => { out[r][c] = (((words[i >> 3] ?? 0) >> (7 - (i & 7))) & 1) === 1 !== flip(r, c); });
    format(m, out);
    const p = penalty(out as boolean[][]);
    if (p < least) { least = p; best = out as boolean[][]; }
  });
  return best;
}

/** How hard a pattern is to read: long runs, blocks, false eyes, imbalance. */
function penalty(q: boolean[][]): number {
  let sum = 0, on = 0;
  const lines = [...q, ...q.map((_, c) => q.map((row) => row[c]))];
  for (const l of lines) {
    for (let i = 0, run = 1; i < N; i++, run++) if (l[i] !== l[i + 1]) { if (run >= 5) sum += run - 2; run = 0; }
    const s = l.map((x) => (x ? 1 : 0)).join('');
    for (let i = 0; i + 11 <= N; i++) if (s.startsWith('10111010000', i) || s.startsWith('00001011101', i)) sum += 40;
  }
  for (let r = 0; r < N; r++) for (let c = 0; c < N; c++) {
    if (q[r][c]) on++;
    if (r && c && q[r][c] === q[r - 1][c] && q[r][c] === q[r][c - 1] && q[r][c] === q[r - 1][c - 1]) sum += 3;
  }
  return sum + Math.floor(Math.abs((on * 100) / (N * N) - 50) / 5) * 10;
}
