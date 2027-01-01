// SPDX-License-Identifier: AGPL-3.0-only

import type { Client } from "@connectrpc/connect";
import { type FileService, type Site, SiteKind } from "@innkeeper/api";
import { formatBytes } from "./nodes.ts";
import { type Brought, isClutter, maxZipBytes, maxZipFiles, zipOf } from "./zip.ts";

// Files of somebody's own for a new site: a ZIP file, or a folder that becomes one here (ADR-0081).

/** What somebody brought: a ZIP file, or files with their paths. */
export type Own = { zip: File } | { files: Brought[] };

/** A file of a folder that somebody dropped, and those in its folders. */
async function under(entry: FileSystemEntry, path: string): Promise<Brought[]> {
  if (isClutter(path)) return [];
  if (entry.isFile) {
    const file = await new Promise<File>((done, no) =>
      (entry as FileSystemFileEntry).file(done, no),
    );
    return [{ path, file }];
  }
  const reader = (entry as FileSystemDirectoryEntry).createReader();
  const out: Brought[] = [];
  // It hands out a hundred at a time, until there are none left.
  for (;;) {
    const some = await new Promise<FileSystemEntry[]>((done, no) => reader.readEntries(done, no));
    if (some.length === 0) return out;
    for (const e of some) {
      out.push(...(await under(e, `${path}/${e.name}`)));
      if (out.length > maxZipFiles) return out;
    }
  }
}

const isZip = (f: File) => /\.zip$/i.test(f.name);

/** What somebody dropped. The browser hands it out only while they do, so this begins at once. */
export async function dropped(data: DataTransfer): Promise<Own> {
  const entries = [...data.items]
    .filter((i) => i.kind === "file")
    .map((i) => ({ entry: i.webkitGetAsEntry?.() ?? undefined, file: i.getAsFile() ?? undefined }));
  const [first] = entries;
  if (entries.length === 1 && first?.file && !first.entry?.isDirectory && isZip(first.file)) {
    return { zip: first.file };
  }
  const files: Brought[] = [];
  for (const { entry, file } of entries) {
    if (entry) files.push(...(await under(entry, entry.name)));
    else if (file) files.push({ path: file.name, file });
  }
  return { files };
}

/** What somebody chose: a folder's files have their paths. */
export function chosen(list: Iterable<File>): Own {
  const all = [...list];
  const [first] = all;
  if (all.length === 1 && first && !first.webkitRelativePath && isZip(first)) return { zip: first };
  return {
    files: all
      .map((file) => ({ path: file.webkitRelativePath || file.name, file }))
      .filter((f) => !isClutter(f.path)),
  };
}

/** Why it cannot be brought so; undefined if it can. */
export function checkOwn(own: Own): string | undefined {
  const sftp = "Bring it with a program, over SFTP.";
  if ("zip" in own) {
    if (own.zip.size === 0) return "This file is empty.";
    return own.zip.size > maxZipBytes
      ? `This file has ${formatBytes(BigInt(own.zip.size))}, and 4 GB can be sent from here. ${sftp}`
      : undefined;
  }
  if (own.files.length === 0) return "There are no files in it.";
  if (own.files.length > maxZipFiles) {
    return `There are more than ${maxZipFiles.toLocaleString("en")} files in it. ${sftp}`;
  }
  const size = own.files.reduce((sum, f) => sum + f.file.size + 200, 0);
  return size > maxZipBytes
    ? `It has ${formatBytes(BigInt(size))}, and 4 GB can be sent from here. ${sftp}`
    : undefined;
}

export type Stage = { step: "packing" | "sending"; done: number; all: number };

/** Sends it to the project's home, and returns its path there. */
export async function sendOwn(
  send: (path: string, file: Blob, onSent: (bytes: number) => void) => Promise<void>,
  own: Own,
  onStage: (stage: Stage) => void,
  signal: AbortSignal,
): Promise<string> {
  const file =
    "zip" in own
      ? own.zip
      : await zipOf(
          own.files,
          (done) => onStage({ step: "packing", done, all: own.files.length }),
          signal,
        );
  const word = Array.from(crypto.getRandomValues(new Uint8Array(8)), (b) =>
    b.toString(16).padStart(2, "0"),
  ).join("");
  // The server takes such files away by itself, also those of which nobody hears again.
  const path = `.innkeeper-upload-${word}.zip`;
  onStage({ step: "sending", done: 0, all: file.size });
  await send(path, file, (done) => onStage({ step: "sending", done, all: file.size }));
  return path;
}

/** The folder that visitors see, from the project's home. */
export const publicFolder = (site: Pick<Site, "name" | "folder">) =>
  site.folder || `sites/${site.name}/public`;

/** Whether nobody has put anything into a site yet. Asked are only sites that may be so. */
export function mayBeNew(site: Pick<Site, "kind" | "wordpress" | "installation">): boolean {
  return site.kind !== SiteKind.APP && !site.wordpress && !site.installation;
}

/** Whether there is nothing in a site's folder but the page that says so. */
export async function isStillNew(
  files: Client<typeof FileService>,
  site: Pick<Site, "name" | "folder" | "projectId">,
): Promise<boolean> {
  const path = publicFolder(site);
  const { entries } = await files.listFiles({ projectId: site.projectId, path });
  const [only] = entries;
  if (entries.length === 0) return true;
  if (entries.length > 1 || only?.name !== "index.html" || only.size > 2_000n) return false;
  const { content } = await files.readFile({
    projectId: site.projectId,
    path: `${path}/index.html`,
  });
  return new TextDecoder().decode(content).includes("<p>This site is ready. Upload its files to ");
}
