// SPDX-License-Identifier: AGPL-3.0-only

// The file manager's helpers (ADR-0024, decision 6). Paths are relative to
// the project's home, as FileService takes them: "" is the home itself.

/** The largest file the editor opens or saves, as the control plane allows. */
export const maxEditorBytes = 2 * 1024 * 1024;

/** The longest name a file may have, in bytes (Linux's NAME_MAX). */
const maxNameBytes = 255;
/** The longest path, in bytes (Linux's PATH_MAX). */
const maxPathBytes = 4096;

const encoder = new TextEncoder();

/** A file or folder in dir. */
export function joinPath(dir: string, name: string): string {
  return dir === "" ? name : `${dir}/${name}`;
}

/** The folder that holds p; "" for what is in the home. */
export function parentPath(p: string): string {
  const at = p.lastIndexOf("/");
  return at < 0 ? "" : p.slice(0, at);
}

/** The last part of a path. */
export function baseName(p: string): string {
  return p.slice(p.lastIndexOf("/") + 1);
}

const pictures: Record<string, string> = {
  jpg: "image/jpeg",
  jpeg: "image/jpeg",
  png: "image/png",
  gif: "image/gif",
  webp: "image/webp",
  avif: "image/avif",
  svg: "image/svg+xml",
  ico: "image/x-icon",
  bmp: "image/bmp",
};

const ending = (name: string) => name.slice(name.lastIndexOf(".") + 1).toLowerCase();

/** The kind of a picture that browsers show, by its name; as the server has them. */
export const pictureType = (name: string): string | undefined =>
  name.includes(".") ? pictures[ending(name)] : undefined;

/** The largest picture that is shown, as the server has it. */
export const maxPictureBytes = 8 * 1024 * 1024;

/** Of which file the beginning is shown. */
export const maxGlimpseBytes = 64 * 1024;

/** Whether a file is known for passwords and keys, by its name: they are not shown to whoever stands behind somebody. */
export const isSecret = (name: string) =>
  /^(\.env(\..*)?|wp-config.*\.php|\.my\.cnf|\.pgpass|\.htpasswd|auth\.json|id_[a-z0-9]+|.*\.(key|pem|p12|pfx))$/i.test(
    name,
  );

/** The first lines of a text. */
export function glimpse(text: string, lines = 12, width = 160): string {
  return text
    .split(/\r?\n/, lines)
    .map((l) => (l.length > width ? `${l.slice(0, width)}…` : l))
    .join("\n")
    .trimEnd();
}

/** A picture for a page, which shows it from its own memory: the server has no address for it. */
export function dataUrl(type: string, bytes: Uint8Array): string {
  let text = "";
  for (let i = 0; i < bytes.length; i += 0x8000) {
    text += String.fromCharCode(...bytes.subarray(i, i + 0x8000));
  }
  return `data:${type};base64,${btoa(text)}`;
}

/** The steps from the home to path, for breadcrumbs. */
export function breadcrumbs(path: string): { label: string; path: string }[] {
  const crumbs = [{ label: "Home", path: "" }];
  if (path === "") return crumbs;
  let at = "";
  for (const part of path.split("/")) {
    at = joinPath(at, part);
    crumbs.push({ label: part, path: at });
  }
  return crumbs;
}

/** absolute relative to home, such as "sites/blog/public"; undefined if it is not in it. */
export function relativeTo(home: string, absolute: string): string | undefined {
  if (absolute === home) return "";
  return absolute.startsWith(`${home}/`) ? absolute.slice(home.length + 1) : undefined;
}

/** Why name cannot be a file's or folder's name, or undefined. */
export function checkFileName(name: string): string | undefined {
  if (name === "") return "Enter a name.";
  if (name.includes("/")) return "A name cannot contain a slash.";
  if (name === "." || name === "..") return "Choose another name.";
  if (name.includes("\0")) return "A name cannot contain a NUL character.";
  if (encoder.encode(name).length > maxNameBytes) return "Use at most 255 bytes.";
  return undefined;
}

/** Why p cannot be a path from the home, or undefined. */
export function checkFilePath(p: string): string | undefined {
  if (p.trim() === "") return "Enter a path from the project's home.";
  if (p.startsWith("/")) return "Give the path from the project's home, without a leading slash.";
  if (p.includes("\0")) return "A path cannot contain a NUL character.";
  if (p.split("/").some((part) => part === "..")) return "A path cannot go up with “..”.";
  if (encoder.encode(p).length > maxPathBytes) return "Use at most 4096 bytes.";
  return undefined;
}

/** A path as the control plane cleans it: no empty or "." parts. */
export function cleanPath(p: string): string {
  return p
    .split("/")
    .filter((part) => part !== "" && part !== ".")
    .join("/");
}

/** Permission bits as ls shows them, such as "rwxr-xr-x". */
export function modeString(mode: number): string {
  const flags = "rwxrwxrwx";
  let out = "";
  for (let i = 0; i < 9; i++) out += mode & (1 << (8 - i)) ? flags[i] : "-";
  return out;
}

/** Permission bits in octal, such as "755". */
export function modeOctal(mode: number): string {
  return (mode & 0o777).toString(8).padStart(3, "0");
}

/** The permission bits written as octal digits, such as "644" or "0755", or undefined. */
export function parseMode(text: string): number | undefined {
  const t = text.trim();
  if (!/^0?[0-7]{3}$/.test(t)) return undefined;
  return Number.parseInt(t, 8);
}

/** A file's text and how its lines end. */
export interface Text {
  text: string;
  lineSeparator: "\n" | "\r\n";
}

/**
 * The text in bytes, if they are UTF-8 without NUL characters. A byte order
 * mark is kept, so that a save gives back the same bytes.
 */
export function decodeText(bytes: Uint8Array): Text | undefined {
  if (bytes.includes(0)) return undefined;
  let text: string;
  try {
    text = new TextDecoder("utf-8", { fatal: true, ignoreBOM: true }).decode(bytes);
  } catch {
    return undefined;
  }
  return { text, lineSeparator: lineSeparatorOf(text) };
}

/**
 * How text's lines end: "\r\n" only if every line ending is, so that a file
 * with mixed endings keeps each of them.
 */
function lineSeparatorOf(text: string): "\n" | "\r\n" {
  const lf = text.split("\n").length - 1;
  const crlf = text.split("\r\n").length - 1;
  return crlf > 0 && crlf === lf ? "\r\n" : "\n";
}

/** The bytes of text, as UTF-8. */
export function encodeText(text: string): Uint8Array {
  return encoder.encode(text);
}

/** The languages the editor colours. */
export type Language = "php" | "html" | "css" | "javascript" | "json" | "markdown" | "yaml" | "xml";

const languages: Record<string, Language> = {
  php: "php",
  phtml: "php",
  inc: "php",
  html: "html",
  htm: "html",
  css: "css",
  js: "javascript",
  mjs: "javascript",
  cjs: "javascript",
  ts: "javascript",
  jsx: "javascript",
  tsx: "javascript",
  json: "json",
  md: "markdown",
  markdown: "markdown",
  yml: "yaml",
  yaml: "yaml",
  xml: "xml",
  svg: "xml",
};

/** The language of a file, from its name, or undefined for plain text. */
export function languageFor(name: string): Language | undefined {
  const dot = name.lastIndexOf(".");
  if (dot <= 0) return undefined;
  return languages[name.slice(dot + 1).toLowerCase()];
}

/** Has the browser save what a link gives, under a name or the server's own. */
export function saveLink(url: string, name = "") {
  const a = document.createElement("a");
  a.href = url;
  a.download = name;
  document.body.append(a);
  a.click();
  a.remove();
}

/** The largest file uploaded or downloaded through the panel. */
export const maxTransferBytes = 4 * 1024 ** 3;
/** How much of a file one upload call carries. */
export const uploadChunkBytes = 1024 * 1024;

/** What sendFile needs of FileService's client. */
export interface UploadClient {
  startUpload(req: {
    projectId: string;
    path: string;
    size: bigint;
    replace: boolean;
  }): Promise<{ uploadId: string; done: boolean }>;
  sendUploadChunk(req: {
    uploadId: string;
    offset: bigint;
    data: Uint8Array;
  }): Promise<{ received: bigint; done: boolean }>;
  cancelUpload(req: { uploadId: string }): Promise<unknown>;
}

/** Thrown by sendFile when its signal stops it. */
export class UploadCancelled extends Error {
  constructor() {
    super("The upload was cancelled.");
  }
}

/**
 * Uploads file to path, in pieces of uploadChunkBytes, one call at a time
 * and in order. onProgress gets the bytes sent so far. When anything stops
 * it, the upload is cancelled on the server, so the file stays as it was.
 */
export async function sendFile(
  client: UploadClient,
  target: { projectId: string; path: string; replace: boolean },
  file: Blob,
  onProgress: (sent: number) => void,
  signal: AbortSignal,
): Promise<void> {
  if (signal.aborted) throw new UploadCancelled();
  const start = await client.startUpload({ ...target, size: BigInt(file.size) });
  if (start.done) {
    onProgress(file.size);
    return;
  }
  let offset = 0;
  try {
    while (offset < file.size) {
      if (signal.aborted) throw new UploadCancelled();
      const data = new Uint8Array(
        await file.slice(offset, offset + uploadChunkBytes).arrayBuffer(),
      );
      const res = await client.sendUploadChunk({
        uploadId: start.uploadId,
        offset: BigInt(offset),
        data,
      });
      offset += data.length;
      onProgress(offset);
      if (res.done) return;
    }
    throw new Error("The server did not confirm that the file arrived whole.");
  } catch (e) {
    void client.cancelUpload({ uploadId: start.uploadId }).catch(() => {
      // It may have ended on the server already.
    });
    throw e;
  }
}
