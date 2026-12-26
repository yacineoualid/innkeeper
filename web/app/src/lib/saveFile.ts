// SPDX-License-Identifier: AGPL-3.0-only

/** Gives the browser a file to save, or one that came in parts. */
export function saveFile(name: string, type: string, content: string | Uint8Array | Uint8Array[]) {
  const all = Array.isArray(content) ? content : [content];
  // Copies: what came over the network may be a part of a larger buffer.
  const parts = all.map((c) => (typeof c === "string" ? c : new Uint8Array(c)));
  const url = URL.createObjectURL(new Blob(parts, { type }));
  const a = document.createElement("a");
  a.href = url;
  a.download = name;
  a.click();
  URL.revokeObjectURL(url);
}

/** Gives the browser a text to save as a file. */
export function saveText(name: string, text: string) {
  saveFile(name, "text/plain;charset=utf-8", text);
}
