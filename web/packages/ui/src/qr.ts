// SPDX-License-Identifier: Apache-2.0

/**
 * A QR code (ISO/IEC 18004) for a short text, such as an address: rows of dark and light squares. It has versions 1
 * to 10 with error correction M, which is a text of up to 213 bytes, and a camera still reads it with a seventh of
 * it covered.
 */
export function qrCode(text: string): boolean[][] {
  const data = new TextEncoder().encode(text);
  const version = blocks.findIndex((b) => {
    const room = b.data * b.count + (b.data + 1) * b.longer;
    return data.length + (blocks.indexOf(b) < 9 ? 2 : 3) <= room;
  });
  const b = blocks[version];
  if (!b) throw new Error("This text is too long for a code.");
  const words = interleave(bytesOf(data, version + 1, b), b);
  // Of the eight masks, that with which a camera confuses least.
  let best: { grid: boolean[][]; bad: number } | undefined;
  for (let mask = 0; mask < 8; mask++) {
    const grid = draw(version + 1, words, mask);
    const bad = badness(grid);
    if (!best || bad < best.bad) best = { grid, bad };
  }
  return best?.grid ?? [];
}

interface Blocks {
  /** How many words of each block correct the others. */
  fix: number;
  /** How many blocks there are, with how many words of data. */
  count: number;
  data: number;
  /** And how many with one word more. */
  longer: number;
}

/** Versions 1 to 10 with error correction M (table 9 of the standard). */
const blocks: Blocks[] = [
  { fix: 10, count: 1, data: 16, longer: 0 },
  { fix: 16, count: 1, data: 28, longer: 0 },
  { fix: 26, count: 1, data: 44, longer: 0 },
  { fix: 18, count: 2, data: 32, longer: 0 },
  { fix: 24, count: 2, data: 43, longer: 0 },
  { fix: 16, count: 4, data: 27, longer: 0 },
  { fix: 18, count: 4, data: 31, longer: 0 },
  { fix: 22, count: 2, data: 38, longer: 2 },
  { fix: 22, count: 3, data: 36, longer: 2 },
  { fix: 26, count: 4, data: 43, longer: 1 },
];

/** The text with what says that it is bytes, and how many, filled up to what fits. */
function bytesOf(data: Uint8Array, version: number, b: Blocks): number[] {
  const bits: number[] = [];
  const put = (value: number, n: number) => {
    for (let i = n - 1; i >= 0; i--) bits.push((value >> i) & 1);
  };
  put(0b0100, 4);
  put(data.length, version < 10 ? 8 : 16);
  for (const byte of data) put(byte, 8);
  const room = b.data * b.count + (b.data + 1) * b.longer;
  put(0, Math.min(4, room * 8 - bits.length));
  while (bits.length % 8) bits.push(0);
  const out: number[] = [];
  for (let i = 0; i < bits.length; i += 8) {
    out.push(bits.slice(i, i + 8).reduce((n, bit) => n * 2 + bit, 0));
  }
  for (let i = 0; out.length < room; i++) out.push(i % 2 ? 0x11 : 0xec);
  return out;
}

// The field of 256 numbers in which it counts.
const exp: number[] = [];
const log: number[] = [];
for (let i = 0, x = 1; i < 255; i++) {
  exp[i] = x;
  log[x] = i;
  x = x < 128 ? x * 2 : (x * 2) ^ 0x11d;
}
const times = (a: number, b: number) =>
  a && b ? (exp[((log[a] ?? 0) + (log[b] ?? 0)) % 255] ?? 0) : 0;

/** The words that correct those of a block (Reed and Solomon). */
function fixing(data: number[], n: number): number[] {
  let by = [1];
  for (let i = 0; i < n; i++) {
    const next = [...by, 0];
    by.forEach((c, j) => {
      next[j + 1] = (next[j + 1] ?? 0) ^ times(c, exp[i] ?? 0);
    });
    by = next;
  }
  const rest = [...data, ...Array<number>(n).fill(0)];
  for (let i = 0; i < data.length; i++) {
    const first = rest[i] ?? 0;
    by.forEach((c, j) => {
      rest[i + j] = (rest[i + j] ?? 0) ^ times(c, first);
    });
  }
  return rest.slice(data.length);
}

/** The blocks mixed, so that a spot takes a little of each and not all of one. */
function interleave(data: number[], b: Blocks): number[] {
  const parts: number[][] = [];
  let at = 0;
  for (let i = 0; i < b.count + b.longer; i++) {
    const n = i < b.count ? b.data : b.data + 1;
    parts.push(data.slice(at, at + n));
    at += n;
  }
  const fixes = parts.map((p) => fixing(p, b.fix));
  const out: number[] = [];
  for (const list of [parts, fixes]) {
    const longest = Math.max(...list.map((p) => p.length));
    for (let i = 0; i < longest; i++) {
      for (const p of list) {
        const word = p[i];
        if (word !== undefined) out.push(word);
      }
    }
  }
  return out;
}

const masks: ((row: number, col: number) => boolean)[] = [
  (r, c) => (r + c) % 2 === 0,
  (r) => r % 2 === 0,
  (_, c) => c % 3 === 0,
  (r, c) => (r + c) % 3 === 0,
  (r, c) => (Math.floor(r / 2) + Math.floor(c / 3)) % 2 === 0,
  (r, c) => ((r * c) % 2) + ((r * c) % 3) === 0,
  (r, c) => (((r * c) % 2) + ((r * c) % 3)) % 2 === 0,
  (r, c) => (((r + c) % 2) + ((r * c) % 3)) % 2 === 0,
];

/** Where the small squares are by which a camera sees that the code is bent. */
function alignments(version: number): number[] {
  if (version === 1) return [];
  const last = version * 4 + 10;
  return version < 7 ? [6, last] : [6, 6 + (last - 6) / 2, last];
}

function draw(version: number, words: number[], mask: number): boolean[][] {
  const size = version * 4 + 17;
  const grid: (boolean | undefined)[][] = Array.from({ length: size }, () =>
    Array<boolean | undefined>(size).fill(undefined),
  );
  const at = (r: number, c: number) => grid[r]?.[c];
  const set = (r: number, c: number, dark: boolean) => {
    const row = grid[r];
    if (row && c >= 0 && c < size) row[c] = dark;
  };
  // The three squares in the corners, each with a light edge.
  for (const [top, left] of [
    [0, 0],
    [0, size - 7],
    [size - 7, 0],
  ] as const) {
    for (let r = -1; r <= 7; r++) {
      for (let c = -1; c <= 7; c++) {
        const ring = Math.max(Math.abs(r - 3), Math.abs(c - 3));
        set(top + r, left + c, ring !== 2 && ring !== 4);
      }
    }
  }
  for (const r of alignments(version)) {
    for (const c of alignments(version)) {
      if (at(r, c) !== undefined) continue; // there is a corner
      for (let y = -2; y <= 2; y++) {
        for (let x = -2; x <= 2; x++) {
          set(r + y, c + x, Math.max(Math.abs(y), Math.abs(x)) !== 1);
        }
      }
    }
  }
  for (let i = 8; i < size - 8; i++) {
    set(6, i, i % 2 === 0);
    set(i, 6, i % 2 === 0);
  }
  set(size - 8, 8, true);
  // Error correction M is 00, then comes the mask, and ten bits that correct both.
  const format = (mask << 10) | rest(mask << 10, 0x537, 10);
  const bit = (n: number, i: number) => ((n >> i) & 1) === 1;
  for (let i = 0; i < 15; i++) {
    const dark = bit(format ^ 0x5412, i);
    // Down the left one, around its corner.
    if (i < 6) set(i, 8, dark);
    else if (i < 8) set(i + 1, 8, dark);
    else if (i === 8) set(8, 7, dark);
    else set(8, 14 - i, dark);
    // And once more, beside the two others.
    if (i < 8) set(8, size - 1 - i, dark);
    else set(size - 15 + i, 8, dark);
  }
  if (version >= 7) {
    const number = (version << 12) | rest(version << 12, 0x1f25, 12);
    for (let i = 0; i < 18; i++) {
      const [a, b] = [Math.floor(i / 3), size - 11 + (i % 3)];
      set(a, b, bit(number, i));
      set(b, a, bit(number, i));
    }
  }
  // The words go up and down in columns of two, from the right.
  const hides = masks[mask];
  let i = 0;
  for (let pair = 0; pair * 2 < size - 1; pair++) {
    // The seventh column has a line of its own.
    const right = size - 1 - pair * 2 - (size - 1 - pair * 2 > 6 ? 0 : 1);
    const up = pair % 2 === 0;
    for (let n = 0; n < size; n++) {
      const r = up ? size - 1 - n : n;
      for (const c of [right, right - 1]) {
        if (at(r, c) !== undefined) continue;
        const dark = bit(words[i >> 3] ?? 0, 7 - (i & 7));
        set(r, c, dark !== (hides?.(r, c) ?? false));
        i++;
      }
    }
  }
  return grid.map((row) => row.map((dark) => dark === true));
}

/** What is left of a number that is divided by another without carrying: its last n bits. */
function rest(value: number, by: number, n: number): number {
  let v = value;
  for (let i = 31 - Math.clz32(v); i >= n; i--) {
    if ((v >> i) & 1) v ^= by << (i - n);
  }
  return v;
}

/** How easily a camera confuses it, by the four rules of the standard. */
function badness(grid: boolean[][]): number {
  const size = grid.length;
  const columns = grid.map((_, c) => grid.map((row) => row[c] ?? false));
  let bad = 0;
  for (const line of [...grid, ...columns]) {
    let run = 0;
    line.forEach((dark, i) => {
      run = i > 0 && dark === line[i - 1] ? run + 1 : 1;
      if (run === 5) bad += 3;
      else if (run > 5) bad += 1;
    });
    const text = line.map((dark) => (dark ? "1" : "0")).join("");
    for (let i = 0; i + 11 <= size; i++) {
      const part = text.slice(i, i + 11);
      if (part === "10111010000" || part === "00001011101") bad += 40;
    }
  }
  for (let r = 1; r < size; r++) {
    for (let c = 1; c < size; c++) {
      const dark = grid[r]?.[c];
      if (dark === grid[r - 1]?.[c] && dark === grid[r]?.[c - 1] && dark === grid[r - 1]?.[c - 1]) {
        bad += 3;
      }
    }
  }
  const dark = grid.flat().filter(Boolean).length;
  return bad + Math.floor(Math.abs((dark * 100) / (size * size) - 50) / 5) * 10;
}
