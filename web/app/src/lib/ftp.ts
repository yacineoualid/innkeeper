// SPDX-License-Identifier: AGPL-3.0-only

import { timestampDate } from "@bufbuild/protobuf/wkt";
import { type FtpAccount, type FtpConnection, FtpDoing, type Site } from "@innkeeper/api";
import { formatDay } from "./format.ts";
import { formatBytes } from "./nodes.ts";

/** The choices of a folder that are none: all files, and one that is typed. */
export const allFolders = "/";
export const otherFolder = "";

/** Why something cannot be the name of an FTP account. The server checks it again. */
export function checkFtpName(name: string): string | undefined {
  if (!name) return "Enter a name, such as designer.";
  return /^[a-z0-9]([a-z0-9._-]{0,30}[a-z0-9])?$/.test(name)
    ? undefined
    : "Use up to 32 letters, digits, dots, hyphens and underscores, such as designer.";
}

/** What an FTP account can see: all files, or the folder of a site. */
export function folderChoices(
  sites: Pick<Site, "name" | "folder">[],
): { folder: string; label: string }[] {
  const seen = new Set<string>();
  const out = [{ folder: allFolders, label: "All files of the project" }];
  for (const s of sites) {
    const folder = s.folder || `sites/${s.name}/public`;
    if (seen.has(folder)) continue;
    seen.add(folder);
    out.push({ folder, label: `The site ${s.name} (${folder})` });
  }
  return out;
}

export function folderText(folder: string): string {
  return folder ? `Sees ${folder}` : "Sees all files of the project";
}

/** When an account was last used, or nothing if the server has not said. */
export function ftpUse(a: FtpAccount, watchedSince: string): string {
  if (a.lastUsed) return `last used on ${formatDay(a.lastUsed)}`;
  if (!watchedSince || !a.createdAt) return "";
  // Somebody made it since the server looks, or it is older than that.
  const made = timestampDate(a.createdAt).toISOString().slice(0, 10);
  return made >= watchedSince ? "not used yet" : `not used since ${formatDay(watchedSince)}`;
}

/** What a connection is doing. */
export function doingText(c: FtpConnection): string {
  switch (c.doing) {
    case FtpDoing.UPLOADS:
      return `Uploads ${c.file}, ${formatBytes(c.bytes)} so far`;
    case FtpDoing.DOWNLOADS:
      return `Downloads ${c.file}, ${formatBytes(c.bytes)} so far`;
  }
  return "Waits";
}
