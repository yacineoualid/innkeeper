// SPDX-License-Identifier: AGPL-3.0-only

import { ConnectError, createClient, type Transport } from "@connectrpc/connect";
import { AccountService, AuthService, StepUpRequiredSchema } from "@innkeeper/api";
import { createPasskey, getPasskey } from "./webauthn.ts";

/**
 * Whether error means that the action needs a passkey used in the last few
 * minutes (ADR-0010). The control plane marks it with a StepUpRequired
 * error detail.
 */
export function isStepUpRequired(error: unknown): boolean {
  return error instanceof ConnectError && error.findDetails(StepUpRequiredSchema).length > 0;
}

/** Asks the signed-in user for one of their own passkeys. */
export async function confirmWithPasskey(transport: Transport): Promise<void> {
  const auth = createClient(AuthService, transport);
  const begin = await auth.beginVerification({});
  const credentialJson = await getPasskey(begin.requestOptionsJson);
  await auth.finishVerification({ ceremonyId: begin.ceremonyId, credentialJson });
}

/**
 * Makes the first passkey of somebody who came with a link of a program (ADR-0065). They have used
 * it with that, so that they need not confirm once more.
 */
export async function makeFirstPasskey(transport: Transport): Promise<void> {
  const account = createClient(AccountService, transport);
  const begin = await account.beginFirstPasskey({});
  const credentialJson = await createPasskey(begin.creationOptionsJson);
  await account.finishAddPasskey({ ceremonyId: begin.ceremonyId, credentialJson });
}

/** Raised when someone closes the passkey confirmation without confirming. */
export class StepUpCancelled extends Error {
  constructor() {
    super("Cancelled.");
    this.name = "StepUpCancelled";
  }
}
