// SPDX-License-Identifier: AGPL-3.0-only

import { createClient } from "@connectrpc/connect";
import { useQuery, useTransport } from "@connectrpc/connect-query";
import { AuthService, SetupService } from "@innkeeper/api";
import { Notice, PrimaryButton } from "@innkeeper/ui";
import { Link } from "@tanstack/react-router";
import { KeyRound } from "lucide-react";
import { type FormEvent, useState } from "react";
import { errorMessage } from "../lib/errors.ts";
import { getPasskey, passkeysSupported } from "../lib/webauthn.ts";

/** Signs in with a passkey, then calls onSignedIn. */
export function SignInForm({
  onSignedIn,
  label = "Sign in with a passkey",
  lost = "Lost your passkeys?",
}: {
  onSignedIn: () => void;
  /** For a page in another language. */
  label?: string;
  lost?: string;
}) {
  const transport = useTransport();
  const setup = useQuery(SetupService.method.getSetupState);
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState<string>();
  const supported = passkeysSupported();

  async function signIn(event: FormEvent) {
    event.preventDefault();
    setBusy(true);
    setError(undefined);
    try {
      const auth = createClient(AuthService, transport);
      const begin = await auth.beginSignIn({});
      const credentialJson = await getPasskey(begin.requestOptionsJson);
      await auth.finishSignIn({ ceremonyId: begin.ceremonyId, credentialJson });
      onSignedIn();
    } catch (e) {
      setError(errorMessage(e));
    } finally {
      setBusy(false);
    }
  }

  return (
    <form onSubmit={signIn} className="flex flex-col gap-4">
      {setup.data?.needsFirstAdmin && (
        <Notice tone="info">
          This installation has no administrator yet. Open the setup link from the server log, or go
          to{" "}
          <Link to="/setup" className="font-medium underline underline-offset-2">
            setup
          </Link>{" "}
          for help.
        </Notice>
      )}
      {!supported && (
        <Notice tone="warning">
          This browser cannot use passkeys here. Use a current browser, and open the panel at its
          own address over HTTPS.
        </Notice>
      )}
      {error && <Notice tone="danger">{error}</Notice>}
      <PrimaryButton busy={busy} disabled={!supported}>
        {!busy && <KeyRound aria-hidden size={16} />}
        {label}
      </PrimaryButton>
      <Link
        to="/recover"
        className="self-center text-sm text-fg-muted underline underline-offset-4 hover:text-fg"
      >
        {lost}
      </Link>
    </form>
  );
}
