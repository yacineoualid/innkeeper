// SPDX-License-Identifier: AGPL-3.0-only

import { errorMessage } from "./errors.ts";
import { StepUpCancelled } from "./stepup.ts";

/** What came of one of many things: what the server said, or why it did not work. */
export interface Came<T, R> {
  item: T;
  value?: R;
  problem?: string;
}

/**
 * Does the same for many things, a few at a time, and keeps going if one does not work. The first goes
 * alone: if a passkey is wanted, somebody is asked once. Whoever closes that ends all of it.
 */
export async function forEach<T, R>(
  items: readonly T[],
  run: (item: T) => Promise<R>,
  onDone: (done: number) => void = () => {},
  atOnce = 4,
): Promise<Came<T, R>[]> {
  const out: Came<T, R>[] = [];
  let next = 0;
  let done = 0;
  const one = async () => {
    const i = next++;
    const item = items[i] as T;
    try {
      out[i] = { item, value: await run(item) };
    } catch (e) {
      if (e instanceof StepUpCancelled) throw e;
      out[i] = { item, problem: errorMessage(e) };
    }
    onDone(++done);
  };
  const some = async () => {
    while (next < items.length) await one();
  };
  if (items.length > 0) await one();
  await Promise.all(Array.from({ length: Math.min(atOnce, items.length - 1) }, some));
  return out;
}
