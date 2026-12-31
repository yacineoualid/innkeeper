// SPDX-License-Identifier: AGPL-3.0-only

// A ZIP file of a folder, made in the browser, so that a folder comes to the server in one piece (ADR-0081).
// Nothing is made smaller: the files stay where they are until they are sent, and only their sums are worked out.

/** A file, and its path in the folder. */
export interface Brought {
  path: string;
  file: File;
}

/** What the format can say without its long form, and what the server unpacks at most. */
export const maxZipBytes = 4 * 1024 ** 3 - 1;
export const maxZipFiles = 50_000;

const table = Uint32Array.from({ length: 256 }, (_, n) => {
  let c = n;
  for (let k = 0; k < 8; k++) c = c & 1 ? 0xedb88320 ^ (c >>> 1) : c >>> 1;
  return c >>> 0;
});

function crc32(data: Uint8Array, before = 0): number {
  let c = ~before;
  for (const b of data) c = (table[(c ^ b) & 0xff] as number) ^ (c >>> 8);
  return ~c >>> 0;
}

/** Such as 4 MB: how much of a file is in memory at a time. */
const chunk = 4 * 1024 * 1024;

async function sumOf(file: Blob): Promise<number> {
  let sum = 0;
  for (let at = 0; at < file.size; at += chunk) {
    sum = crc32(new Uint8Array(await file.slice(at, at + chunk).arrayBuffer()), sum);
  }
  return sum;
}

/** What systems put into each folder, and what a program keeps its history in: nobody means to bring it. */
const clutter = /(^|\/)(\.DS_Store|Thumbs\.db|desktop\.ini|__MACOSX(\/|$)|\.git(\/|$))/;

export const isClutter = (path: string) => clutter.test(path);

function header(sign: number, size: number, fields: [number, 2 | 4][], tail: Uint8Array[]) {
  const out = new Uint8Array(size);
  const view = new DataView(out.buffer);
  view.setUint32(0, sign, true);
  let at = 4;
  for (const [value, bytes] of fields) {
    if (bytes === 2) view.setUint16(at, value, true);
    else view.setUint32(at, value, true);
    at += bytes;
  }
  return [out, ...tail] as BlobPart[];
}

/** Packs files into one. onPacked says how many are in it by now. */
export async function zipOf(
  files: Brought[],
  onPacked: (n: number) => void = () => {},
  signal?: AbortSignal,
): Promise<Blob> {
  const parts: BlobPart[] = [];
  const list: BlobPart[] = [];
  const text = new TextEncoder();
  let at = 0;
  let listed = 0;
  let n = 0;
  for (const { path, file } of files) {
    signal?.throwIfAborted();
    const name = text.encode(path);
    const sum = await sumOf(file);
    // When it was changed: in the way of 1980, which knows no time zones, and then exactly.
    const seconds = Math.max(0, Math.floor(file.lastModified / 1000));
    const d = new Date(Math.max(file.lastModified, Date.UTC(1980, 0, 1)));
    const time = (d.getUTCHours() << 11) | (d.getUTCMinutes() << 5) | (d.getUTCSeconds() >> 1);
    const day =
      (Math.min(127, d.getUTCFullYear() - 1980) << 9) |
      ((d.getUTCMonth() + 1) << 5) |
      d.getUTCDate();
    const exact = new Uint8Array(9);
    const view = new DataView(exact.buffer);
    view.setUint16(0, 0x5455, true);
    view.setUint16(2, 5, true);
    view.setUint8(4, 1);
    view.setUint32(5, seconds, true);
    const same: [number, 2 | 4][] = [
      [20, 2], // the version that can read it
      [0x0800, 2], // names in UTF-8
      [0, 2], // as they are
      [time, 2],
      [day, 2],
      [sum, 4],
      [file.size, 4],
      [file.size, 4],
      [name.length, 2],
      [exact.length, 2],
    ];
    parts.push(...header(0x04034b50, 30, same, [name, exact]), file);
    list.push(
      ...header(
        0x02014b50,
        46,
        [[20, 2], ...same, [0, 2], [0, 2], [0, 2], [0, 4], [at, 4]],
        [name, exact],
      ),
    );
    at += 30 + name.length + exact.length + file.size;
    listed += 46 + name.length + exact.length;
    onPacked(++n);
  }
  const end = header(
    0x06054b50,
    22,
    [
      [0, 2],
      [0, 2],
      [n, 2],
      [n, 2],
      [listed, 4],
      [at, 4],
      [0, 2],
    ],
    [],
  );
  return new Blob([...parts, ...list, ...end], { type: "application/zip" });
}
