// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

// A small QR code encoder (ISO/IEC 18004), for the two-factor set-up's otpauth:// link (spec 089):
// byte mode, error correction level M, versions 1 to 40, the mask with the lowest penalty. The
// code is drawn in the browser from this; nothing is asked of another host.

// Level M: error correction codewords per block and number of blocks, by version (index 0 unused).
const EC_PER_BLOCK = [0, 10, 16, 26, 18, 24, 16, 18, 22, 22, 26, 30, 22, 22, 24, 24, 28, 28, 26, 26, 26, 26, 28, 28, 28, 28, 28, 28, 28, 28, 28, 28, 28, 28, 28, 28, 28, 28, 28, 28, 28];
const BLOCKS = [0, 1, 1, 1, 2, 2, 4, 4, 4, 5, 5, 5, 8, 9, 9, 10, 10, 11, 13, 14, 16, 17, 17, 18, 20, 21, 23, 25, 26, 28, 29, 31, 33, 35, 37, 38, 40, 43, 45, 47, 49];
const LEVEL_M_BITS = 0; // the two format bits of level M

// rsMultiply multiplies in GF(2^8) modulo x^8 + x^4 + x^3 + x^2 + 1.
function rsMultiply(x: number, y: number): number {
  let z = 0;
  for (let i = 7; i >= 0; i--) {
    z = (z << 1) ^ ((z >>> 7) * 0x11d);
    z ^= ((y >>> i) & 1) * x;
  }
  return z & 0xff;
}

// rsDivisor is the generator polynomial of the given degree, highest coefficient dropped.
export function rsDivisor(degree: number): number[] {
  const result = new Array<number>(degree).fill(0);
  result[degree - 1] = 1;
  let root = 1;
  for (let i = 0; i < degree; i++) {
    for (let j = 0; j < result.length; j++) {
      result[j] = rsMultiply(result[j] ?? 0, root) ^ (j + 1 < result.length ? (result[j + 1] ?? 0) : 0);
    }
    root = rsMultiply(root, 0x02);
  }
  return result;
}

// rsRemainder is the error correction codewords of data.
export function rsRemainder(data: number[], divisor: number[]): number[] {
  const result = divisor.map(() => 0);
  for (const b of data) {
    const factor = b ^ (result.shift() ?? 0);
    result.push(0);
    divisor.forEach((coef, i) => (result[i] = (result[i] ?? 0) ^ rsMultiply(coef, factor)));
  }
  return result;
}

// rawModules is how many modules of a version carry data and error correction.
function rawModules(ver: number): number {
  let result = (16 * ver + 128) * ver + 64;
  if (ver >= 2) {
    const numAlign = Math.floor(ver / 7) + 2;
    result -= (25 * numAlign - 10) * numAlign - 55;
    if (ver >= 7) result -= 36;
  }
  return result;
}

const ecPerBlock = (ver: number) => EC_PER_BLOCK[ver] ?? 0;
const blockCount = (ver: number) => BLOCKS[ver] ?? 1;
const dataCodewords = (ver: number) => Math.floor(rawModules(ver) / 8) - ecPerBlock(ver) * blockCount(ver);

function alignmentPositions(ver: number): number[] {
  if (ver === 1) return [];
  const size = ver * 4 + 17;
  const numAlign = Math.floor(ver / 7) + 2;
  const step = Math.floor((ver * 8 + numAlign * 3 + 5) / (numAlign * 4 - 4)) * 2;
  const result = [6];
  for (let pos = size - 7; result.length < numAlign; pos -= step) result.splice(1, 0, pos);
  return result;
}

// formatBits are the 15 format bits of level M with a mask.
export function formatBits(mask: number): number {
  const data = (LEVEL_M_BITS << 3) | mask;
  let rem = data;
  for (let i = 0; i < 10; i++) rem = (rem << 1) ^ ((rem >>> 9) * 0x537);
  return ((data << 10) | rem) ^ 0x5412;
}

// versionBits are the 18 version bits of versions 7 and up.
export function versionBits(ver: number): number {
  let rem = ver;
  for (let i = 0; i < 12; i++) rem = (rem << 1) ^ ((rem >>> 11) * 0x1f25);
  return (ver << 12) | rem;
}

const bit = (x: number, i: number) => ((x >>> i) & 1) !== 0;

const MASKS: ((x: number, y: number) => boolean)[] = [
  (x, y) => (x + y) % 2 === 0,
  (_x, y) => y % 2 === 0,
  (x) => x % 3 === 0,
  (x, y) => (x + y) % 3 === 0,
  (x, y) => (Math.floor(x / 3) + Math.floor(y / 2)) % 2 === 0,
  (x, y) => ((x * y) % 2) + ((x * y) % 3) === 0,
  (x, y) => (((x * y) % 2) + ((x * y) % 3)) % 2 === 0,
  (x, y) => (((x + y) % 2) + ((x * y) % 3)) % 2 === 0,
];

// encodeData makes the data codewords of text in byte mode for a version.
function encodeData(bytes: Uint8Array, ver: number): number[] {
  const bits: number[] = [];
  const put = (v: number, n: number) => {
    for (let i = n - 1; i >= 0; i--) bits.push((v >>> i) & 1);
  };
  put(0b0100, 4);
  put(bytes.length, ver < 10 ? 8 : 16);
  bytes.forEach((b) => put(b, 8));
  const capacity = dataCodewords(ver) * 8;
  put(0, Math.min(4, capacity - bits.length));
  while (bits.length % 8 !== 0) bits.push(0);
  const out: number[] = [];
  for (let i = 0; i < bits.length; i += 8) out.push(bits.slice(i, i + 8).reduce((a, b) => (a << 1) | b, 0));
  for (let pad = 0xec; out.length < dataCodewords(ver); pad ^= 0xec ^ 0x11) out.push(pad);
  return out;
}

// interleave splits data into blocks, adds each block's error correction and interleaves them.
function interleave(data: number[], ver: number): number[] {
  const numBlocks = blockCount(ver);
  const ecLen = ecPerBlock(ver);
  const raw = Math.floor(rawModules(ver) / 8);
  const numShort = numBlocks - (raw % numBlocks);
  const shortLen = Math.floor(raw / numBlocks);
  const divisor = rsDivisor(ecLen);
  const blocks: number[][] = [];
  for (let i = 0, k = 0; i < numBlocks; i++) {
    const dat = data.slice(k, k + shortLen - ecLen + (i < numShort ? 0 : 1));
    k += dat.length;
    const ec = rsRemainder(dat, divisor);
    if (i < numShort) dat.push(0); // a placeholder, skipped below, so every block has the same length
    blocks.push(dat.concat(ec));
  }
  const out: number[] = [];
  const width = blocks[0]?.length ?? 0;
  for (let i = 0; i < width; i++) {
    blocks.forEach((b, j) => {
      if (i !== shortLen - ecLen || j >= numShort) out.push(b[i] ?? 0);
    });
  }
  return out;
}

// QR is a square of modules: true is dark.
export type QR = boolean[][];

// encodeQR encodes text, or throws when it does not fit version 40 at level M.
export function encodeQR(text: string): QR {
  const bytes = new TextEncoder().encode(text);
  let ver = 1;
  for (; ver <= 40; ver++) {
    if (4 + (ver < 10 ? 8 : 16) + bytes.length * 8 <= dataCodewords(ver) * 8) break;
  }
  if (ver > 40) throw new Error("qr: too long");
  const size = ver * 4 + 17;
  // Flat arrays, row by row: modules (true is dark) and which ones are function patterns.
  const modules = new Array<boolean>(size * size).fill(false);
  const fn = new Array<boolean>(size * size).fill(false);
  const set = (x: number, y: number, dark: boolean) => {
    modules[y * size + x] = dark;
    fn[y * size + x] = true;
  };
  const isFn = (x: number, y: number) => fn[y * size + x] ?? true;
  // Timing patterns, finders, alignment patterns, version and (reserved) format areas.
  for (let i = 0; i < size; i++) {
    set(6, i, i % 2 === 0);
    set(i, 6, i % 2 === 0);
  }
  for (const [cx, cy] of [[3, 3], [size - 4, 3], [3, size - 4]] as const) {
    for (let dy = -4; dy <= 4; dy++) {
      for (let dx = -4; dx <= 4; dx++) {
        const x = cx + dx, y = cy + dy;
        if (x >= 0 && x < size && y >= 0 && y < size) {
          const d = Math.max(Math.abs(dx), Math.abs(dy));
          set(x, y, d !== 2 && d !== 4);
        }
      }
    }
  }
  const align = alignmentPositions(ver);
  const last = align.length - 1;
  align.forEach((ax, i) =>
    align.forEach((ay, j) => {
      if ((i === 0 && j === 0) || (i === 0 && j === last) || (i === last && j === 0)) return;
      for (let dy = -2; dy <= 2; dy++) for (let dx = -2; dx <= 2; dx++) set(ax + dx, ay + dy, Math.max(Math.abs(dx), Math.abs(dy)) !== 1);
    }),
  );
  const drawFormat = (mask: number) => {
    const b = formatBits(mask);
    for (let i = 0; i <= 5; i++) set(8, i, bit(b, i));
    set(8, 7, bit(b, 6));
    set(8, 8, bit(b, 7));
    set(7, 8, bit(b, 8));
    for (let i = 9; i < 15; i++) set(14 - i, 8, bit(b, i));
    for (let i = 0; i < 8; i++) set(size - 1 - i, 8, bit(b, i));
    for (let i = 8; i < 15; i++) set(8, size - 15 + i, bit(b, i));
    set(8, size - 8, true); // the dark module
  };
  drawFormat(0);
  if (ver >= 7) {
    const v = versionBits(ver);
    for (let i = 0; i < 18; i++) {
      const a = size - 11 + (i % 3), b = Math.floor(i / 3);
      set(a, b, bit(v, i));
      set(b, a, bit(v, i));
    }
  }
  // The codewords, in the zigzag.
  const words = interleave(encodeData(bytes, ver), ver);
  let k = 0;
  for (let right = size - 1; right >= 1; right -= 2) {
    if (right === 6) right = 5;
    for (let vert = 0; vert < size; vert++) {
      for (let j = 0; j < 2; j++) {
        const x = right - j;
        const upward = ((right + 1) & 2) === 0;
        const y = upward ? size - 1 - vert : vert;
        if (!isFn(x, y) && k < words.length * 8) {
          modules[y * size + x] = bit(words[k >>> 3] ?? 0, 7 - (k & 7));
          k++;
        }
      }
    }
  }
  const applyMask = (m: number) => {
    const mask = MASKS[m] ?? MASKS[0];
    for (let y = 0; y < size; y++) for (let x = 0; x < size; x++) if (!isFn(x, y) && mask?.(x, y)) modules[y * size + x] = !modules[y * size + x];
  };
  let best = 0;
  let bestScore = Infinity;
  for (let m = 0; m < 8; m++) {
    applyMask(m);
    drawFormat(m);
    const score = penalty(toRows(modules, size));
    if (score < bestScore) {
      best = m;
      bestScore = score;
    }
    applyMask(m); // XOR again undoes it
  }
  applyMask(best);
  drawFormat(best);
  return toRows(modules, size);
}

const toRows = (flat: boolean[], size: number): QR => Array.from({ length: size }, (_, y) => flat.slice(y * size, (y + 1) * size));

// penalty scores a masked symbol by the four rules of the standard; the lowest is used.
export function penalty(m: QR): number {
  const size = m.length;
  const at = (x: number, y: number) => m[y]?.[x] ?? false;
  let score = 0;
  const line = (get: (i: number) => boolean) => {
    let run = 1;
    for (let i = 1; i <= size; i++) {
      if (i < size && get(i) === get(i - 1)) run++;
      else {
        if (run >= 5) score += 3 + (run - 5);
        run = 1;
      }
    }
    // A finder-like pattern, 1:1:3:1:1 with four light modules on a side.
    for (let i = 0; i + 10 < size; i++) {
      const p = [1, 0, 1, 1, 1, 0, 1, 0, 0, 0, 0];
      let fwd = true, back = true;
      for (let j = 0; j < 11; j++) {
        if (get(i + j) !== (p[j] === 1)) fwd = false;
        if (get(i + j) !== (p[10 - j] === 1)) back = false;
      }
      if (fwd) score += 40;
      if (back) score += 40;
    }
  };
  for (let y = 0; y < size; y++) line((x) => at(x, y));
  for (let x = 0; x < size; x++) line((y) => at(x, y));
  let dark = 0;
  for (let y = 0; y < size; y++) {
    for (let x = 0; x < size; x++) {
      const v = at(x, y);
      if (v) dark++;
      if (x + 1 < size && y + 1 < size && v === at(x + 1, y) && v === at(x, y + 1) && v === at(x + 1, y + 1)) score += 3;
    }
  }
  const total = size * size;
  score += Math.floor(Math.abs(dark * 20 - total * 10) / total) * 10;
  return score;
}
