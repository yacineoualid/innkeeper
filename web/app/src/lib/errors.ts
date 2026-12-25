// SPDX-License-Identifier: AGPL-3.0-only

import { Code, ConnectError } from "@connectrpc/connect";
import { sentence } from "./format.ts";
import { describePasskeyError } from "./webauthn.ts";

/** A message for people from an API or browser error. */
export function errorMessage(error: unknown): string {
  const passkey = describePasskeyError(error);
  if (passkey) return passkey;
  if (error instanceof ConnectError) {
    if (error.code === Code.Unavailable || error.code === Code.Unknown) {
      return "Innkeeper did not answer. Try again in a moment. If that does not help, its server is down, or innkeeper-core does not run.";
    }
    return sentence(error.rawMessage);
  }
  return error instanceof Error ? error.message : "Something went wrong.";
}

/** Whether error means that the caller is not signed in. */
export function isUnauthenticated(error: unknown): boolean {
  return error instanceof ConnectError && error.code === Code.Unauthenticated;
}
