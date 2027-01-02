// SPDX-License-Identifier: AGPL-3.0-only

import { MethodOptions_IdempotencyLevel } from "@bufbuild/protobuf/wkt";
import type { Interceptor } from "@connectrpc/connect";

const listeners = new Set<() => void>();
let soon: ReturnType<typeof setTimeout> | undefined;

/** Tells of a change that was not made by a call, such as the end of something that took a while. */
export function tellChange() {
  for (const tell of listeners) tell();
}

/** Several changes that come one after the other, such as the parts of an upload, are told once. */
const together = 300;

/** Notes each change that Innkeeper has made for this page. */
export const noteChange: Interceptor = (next) => async (request) => {
  const answer = await next(request);
  const { idempotency } = request.method;
  if (!request.stream && idempotency !== MethodOptions_IdempotencyLevel.NO_SIDE_EFFECTS) {
    clearTimeout(soon);
    soon = setTimeout(tellChange, together);
  }
  return answer;
};

/**
 * Tells of changes, wherever on the page they were made: for what depends on all of them, such as the list
 * of what waits. A page asks anew for its own things itself.
 */
export function onChange(tell: () => void): () => void {
  listeners.add(tell);
  return () => {
    listeners.delete(tell);
  };
}
