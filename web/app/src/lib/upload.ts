// SPDX-License-Identifier: AGPL-3.0-only

import { Code, ConnectError } from "@connectrpc/connect";
import { useEffect, useRef, useState } from "react";
import { errorMessage } from "./errors.ts";
import { UploadCancelled } from "./files.ts";

/** How much goes in one call, and how much of a file is hashed to know it again. */
const part = 1 << 20;

/** For how long somebody without a connection is waited for: 1, 2, 4… seconds, in all some minutes. */
const pauses = [1, 2, 4, 8, 15, 30, 60, 60];

/** Who takes a large file: both calls say how much of it is there. */
export interface Taker {
  begin(file: { name: string; size: bigint; beginning: Uint8Array }): Promise<{ have: bigint }>;
  part(offset: bigint, data: Uint8Array): Promise<{ have: bigint }>;
}

/** Gets how much is there, and whether nobody answers just now. */
export type OnProgress = (have: number, away: boolean) => void;

/**
 * Whether it can go well a moment later: nobody answers, or the server is busy. The client says
 * "unknown" of a connection that broke, as the browser does not say why.
 */
const passes = (e: unknown) =>
  e instanceof ConnectError && (e.code === Code.Unavailable || e.code === Code.Unknown);

/**
 * Uploads a file, from where the server is: what came before a break stays there. It waits
 * for a connection that is away for some minutes. When the signal stops it, what came stays, too.
 */
export async function sendInParts(
  to: Taker,
  file: File,
  onProgress: OnProgress,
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
    to.begin({ name: file.name, size: BigInt(file.size), beginning }),
  );
  have = Number(begun.have);
  onProgress(have, false);
  let still = 0;
  while (have < file.size) {
    const at = have;
    const data = new Uint8Array(await file.slice(at, at + part).arrayBuffer());
    const got = await patiently(() => to.part(BigInt(at), data));
    have = Number(got.have);
    onProgress(have, false);
    // The answer to the part before may have been lost, so it can be one behind; not more often.
    still = have > at ? 0 : still + 1;
    if (still > 5) throw new Error("The server does not take the file. Try it again later.");
  }
}

/** A file that is on its way. */
export interface Sending {
  name: string;
  size: number;
  have: number;
  /** Nobody answers just now. */
  away: boolean;
}

/** Sends a file, says how far it is, and asks before the page is left meanwhile. */
export function useUpload(
  send: (file: File, onProgress: OnProgress, signal: AbortSignal) => Promise<void>,
  onChange: () => Promise<unknown>,
) {
  const [sending, setSending] = useState<Sending>();
  const [error, setError] = useState<string>();
  const abort = useRef<AbortController>(undefined);
  useEffect(() => () => abort.current?.abort(), []);
  const active = sending !== undefined;
  useEffect(() => {
    if (!active) return;
    const warn = (e: BeforeUnloadEvent) => e.preventDefault();
    window.addEventListener("beforeunload", warn);
    return () => window.removeEventListener("beforeunload", warn);
  }, [active]);
  return {
    sending,
    error,
    setError,
    async start(file: File) {
      const stop = new AbortController();
      abort.current = stop;
      setError(undefined);
      const is = { name: file.name, size: file.size };
      setSending({ ...is, have: 0, away: false });
      try {
        await send(file, (have, away) => setSending({ ...is, have, away }), stop.signal);
      } catch (e) {
        if (!(e instanceof UploadCancelled)) setError(errorMessage(e));
      }
      await onChange();
      setSending(undefined);
    },
    stop: () => abort.current?.abort(),
  };
}
