// SPDX-License-Identifier: AGPL-3.0-only

import { Code, ConnectError } from "@connectrpc/connect";
import { isOurs } from "./brand.ts";
import { sentence } from "./format.ts";
import { describePasskeyError } from "./webauthn.ts";

/** A message for people from an API or browser error. */
export function errorMessage(error: unknown): string {
  const passkey = describePasskeyError(error);
  if (passkey) return passkey;
  if (error instanceof ConnectError) {
    // Unavailable is also what Innkeeper says when somebody else does not answer it, such
    // as a server or a provider. Then it says who. What stands between it and the browser
    // says no more than "HTTP 502".
    const silent =
      error.code === Code.Unknown ||
      (error.code === Code.Unavailable && /^(HTTP \d+)?$/.test(error.rawMessage));
    if (silent) {
      return `The panel did not answer. Try again in a moment. If that does not help, its server is down${isOurs(location.pathname) ? ", or innkeeper-core does not run" : ""}.`;
    }
    return sentence(error.rawMessage);
  }
  return error instanceof Error ? error.message : "Something went wrong.";
}

/** Whether error means that the caller is not signed in. */
export function isUnauthenticated(error: unknown): boolean {
  return error instanceof ConnectError && error.code === Code.Unauthenticated;
}
