// SPDX-License-Identifier: AGPL-3.0-only

/** Gives the browser a file to save. */
export function saveFile(name: string, type: string, content: string | Uint8Array) {
  // A copy: what came over the network may be a part of a larger buffer.
  const part = typeof content === "string" ? content : new Uint8Array(content);
  const url = URL.createObjectURL(new Blob([part], { type }));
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
