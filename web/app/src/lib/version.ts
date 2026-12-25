// SPDX-License-Identifier: AGPL-3.0-only

import type { Interceptor } from "@connectrpc/connect";
import { useSyncExternalStore } from "react";

/** In answers to people who are signed in: the control plane's version. */
const header = "Innkeeper-Version";

/** The version from which this page came, once an answer told it. */
let own = "";
let outdated = false;
const listeners = new Set<() => void>();

/** Notes a version that answered. */
export function noteAnswer(version: string | null) {
  if (!version) return;
  own ||= version;
  if (outdated || version === own) return;
  outdated = true;
  for (const tell of listeners) tell();
}

/** Has noteAnswer see each answer. */
export const noteVersion: Interceptor = (next) => async (request) => {
  const answer = await next(request);
  noteAnswer(answer.header.get(header));
  return answer;
};

/** Forgets all of it, for tests. */
export function forgetVersion() {
  own = "";
  outdated = false;
}

/**
 * Whether the control plane is of another version than this page, whose
 * programs may not fit it any more (ADR-0033, decision 12).
 */
export function useOutdated(): boolean {
  return useSyncExternalStore(
    (tell) => {
      listeners.add(tell);
      return () => listeners.delete(tell);
    },
    () => outdated,
  );
}
