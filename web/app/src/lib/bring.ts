// SPDX-License-Identifier: AGPL-3.0-only

import { Code, ConnectError } from "@connectrpc/connect";
import { BringState, DomainPlace, type ReadBringingResponse } from "@innkeeper/api";
import type { Tone } from "@innkeeper/ui";
import { UploadCancelled } from "./files.ts";
import { formatBytes } from "./nodes.ts";

/** How much goes in one call, and how much of a file is hashed to know it again. */
const part = 1 << 20;

/** For how long somebody without a connection is waited for: 1, 2, 4… seconds, in all some minutes. */
const pauses = [1, 2, 4, 8, 15, 30, 60, 60];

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

/**
 * Whether it can go well a moment later: nobody answers, or the server is busy. The client says
 * "unknown" of a connection that broke, as the browser does not say why.
 */
const passes = (e: unknown) =>
  e instanceof ConnectError && (e.code === Code.Unavailable || e.code === Code.Unknown);

/**
 * Uploads an archive, from where the server is: what came before a break stays there. It waits
 * for a connection that is away for some minutes. onProgress gets how much is there, and
 * whether nobody answers just now. When the signal stops it, what came stays, too.
 */
export async function sendArchive(
  client: BringClient,
  projectId: string,
  file: File,
  onProgress: (have: number, away: boolean) => void,
  signal: AbortSignal,
  wait: (seconds: number) => Promise<unknown> = (s) => new Promise((r) => setTimeout(r, s * 1000)),
): Promise<void> {
  let have = 0;
  const stopped = new Promise((r) => signal.addEventListener("abort", r, { once: true }));
  async function patiently<T>(call: () => Promise<T>): Promise<T> {
    for (const pause of pauses) {
      if (signal.aborted) throw new UploadCancelled();
      try {
        return await call();
      } catch (e) {
        if (!passes(e)) throw e;
        onProgress(have, true);
        await Promise.race([wait(pause), stopped]);
      }
    }
    if (signal.aborted) throw new UploadCancelled();
    return call();
  }
  const first = await file.slice(0, part).arrayBuffer();
  const beginning = new Uint8Array(await crypto.subtle.digest("SHA-256", first));
  const begun = await patiently(() =>
    client.beginUpload({ projectId, name: file.name, size: BigInt(file.size), beginning }),
  );
  have = Number(begun.have);
  onProgress(have, false);
  let still = 0;
  while (have < file.size) {
    const at = have;
    const data = new Uint8Array(await file.slice(at, at + part).arrayBuffer());
    const got = await patiently(() =>
      client.uploadPart({ projectId, uploadId: begun.uploadId, offset: BigInt(at), data }),
    );
    have = Number(got.have);
    onProgress(have, false);
    // The answer to the part before may have been lost, so it can be one behind; not more often.
    still = have > at ? 0 : still + 1;
    if (still > 5) throw new Error("The server does not take the file. Try it again later.");
  }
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
