// SPDX-License-Identifier: AGPL-3.0-only

import { Code, ConnectError } from "@connectrpc/connect";
import { describePasskeyError } from "./webauthn.ts";

/** A message for people from an API or browser error. */
export function errorMessage(error: unknown): string {
  const passkey = describePasskeyError(error);
  if (passkey) return passkey;
  if (error instanceof ConnectError) {
    if (error.code === Code.Unavailable || error.code === Code.Unknown) {
      return "The control plane did not answer. Check that innkeeper-core is running, then try again.";
    }
    return capitalise(error.rawMessage);
  }
  return error instanceof Error ? error.message : "Something went wrong.";
}

/** Whether error means that the caller is not signed in. */
export function isUnauthenticated(error: unknown): boolean {
  return error instanceof ConnectError && error.code === Code.Unauthenticated;
}

function capitalise(text: string): string {
  const sentence = text.charAt(0).toUpperCase() + text.slice(1);
  return /[.!?]$/.test(sentence) ? sentence : `${sentence}.`;
}
