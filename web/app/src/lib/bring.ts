// SPDX-License-Identifier: AGPL-3.0-only

import { type Account, BringState, DomainPlace, type ReadBringingResponse } from "@innkeeper/api";
import type { Tone } from "@innkeeper/ui";
import { formatBytes } from "./nodes.ts";
import { Permission } from "./session.ts";
import { type OnProgress, sendInParts } from "./upload.ts";

/** Whether somebody may bring a site into a project: whoever may remove it. */
export const mayBring = (project: Account) => project.permissions.includes(Permission.ProjectsMake);

/** The part of the service's client that sendArchive needs. */
export interface BringClient {
  beginUpload(req: {
    projectId: string;
    name: string;
    size: bigint;
    beginning: Uint8Array;
  }): Promise<{ have: bigint; uploadId: string }>;
  uploadPart(req: {
    projectId: string;
    uploadId: string;
    offset: bigint;
    data: Uint8Array;
  }): Promise<{ have: bigint }>;
}

/** Uploads an archive into a project, as sendInParts does. */
export async function sendArchive(
  client: BringClient,
  projectId: string,
  file: File,
  onProgress: OnProgress,
  signal: AbortSignal,
  wait?: (seconds: number) => Promise<unknown>,
): Promise<void> {
  let uploadId = "";
  await sendInParts(
    {
      begin: async (f) => {
        const begun = await client.beginUpload({ projectId, ...f });
        uploadId = begun.uploadId;
        return begun;
      },
      part: (offset, data) => client.uploadPart({ projectId, uploadId, offset, data }),
    },
    file,
    onProgress,
    signal,
    wait,
  );
}

/** What is wrong with a file before anything of it is sent; empty if nothing is. */
export function checkArchive(file: Pick<File, "name" | "size">, most: bigint): string {
  if (file.size === 0) return "This file is empty.";
  if (!/\.(tar\.gz|tgz|tar)$/i.test(file.name)) {
    return "This is not a full backup of cPanel. Its name begins with backup- and ends with .tar.gz.";
  }
  if (BigInt(file.size) > most) {
    return `This file has ${formatBytes(BigInt(file.size))}, and your project can take one of ${formatBytes(most)}. Ask your host.`;
  }
  return "";
}

/** Whether the server is at it, so that the page asks again soon. */
export const bringGoesOn = (r: Pick<ReadBringingResponse, "state" | "archive"> | undefined) =>
  !!r?.archive?.going ||
  r?.state === BringState.LOOKING ||
  r?.state === BringState.FILLING ||
  r?.state === BringState.EMPTYING;

/** Whether a project has something of an account that somebody brings. */
export const isBringing = (r: ReadBringingResponse | undefined) =>
  r !== undefined && (r.archive !== undefined || r.state !== BringState.UNSPECIFIED);

/** What the server is at, in words. */
export function bringWords(
  r: Pick<ReadBringingResponse, "state" | "at" | "bytesRead" | "bytes">,
): string {
  const read =
    r.bytesRead > 0n && r.bytes > 0n
      ? ` ${formatBytes(r.bytesRead)} of ${formatBytes(r.bytes)} are read.`
      : "";
  if (r.state === BringState.EMPTYING) return "Your project is being emptied.";
  if (r.state === BringState.LOOKING) {
    return `We look into your backup, and make a list of what is in it.${read}`;
  }
  switch (r.at) {
    case "":
    case "starting":
      return "It begins.";
    case "waiting":
      return "It waits for its turn on the server.";
    case "places":
      return "The places for your files are made.";
    case "files":
      return `Your files are unpacked.${read}`;
    case "mail":
      return `Your mailboxes are filled.${read}`;
    case "certificates":
      return "Your certificates are taken over.";
    default:
      return `Your database ${r.at} is loaded.${read}`;
  }
}

/** Where visitors or mail of a domain go. */
export function placeWords(p: DomainPlace): { label: string; tone: Tone } {
  switch (p) {
    case DomainPlace.HERE:
      return { label: "Come here", tone: "success" };
    case DomainPlace.OLD:
    case DomainPlace.ELSE:
      return { label: "Go to your old host", tone: "warning" };
    case DomainPlace.NONE:
      return { label: "Go nowhere", tone: "warning" };
    default:
      return { label: "Not known just now", tone: "neutral" };
  }
}
