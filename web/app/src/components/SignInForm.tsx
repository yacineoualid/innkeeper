// SPDX-License-Identifier: AGPL-3.0-only

import { createClient } from "@connectrpc/connect";
import { useQuery, useTransport } from "@connectrpc/connect-query";
import { AuthService, SetupService } from "@innkeeper/api";
import { Button, Notice } from "@innkeeper/ui";
import { Link } from "@tanstack/react-router";
import { KeyRound } from "lucide-react";
import { type FormEvent, useState } from "react";
import { errorMessage } from "../lib/errors.ts";
import type { FrontLanguage } from "../lib/frontWords.ts";
import { wayInWords } from "../lib/wayInWords.ts";
import { getPasskey, passkeysSupported } from "../lib/webauthn.ts";

/** Signs in with a passkey, then calls onSignedIn. */
export function SignInForm({
  onSignedIn,
  language = "en",
}: {
  onSignedIn: () => void;
  language?: FrontLanguage;
}) {
  const w = wayInWords[language];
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
          {w.noAdmin}{" "}
          <Link to="/setup" className="font-medium underline underline-offset-2">
            {w.toSetup}
          </Link>
        </Notice>
      )}
      {!supported && <Notice tone="warning">{w.unsupported}</Notice>}
      {error && <Notice tone="danger">{error}</Notice>}
      <Button
        type="submit"
        variant="primary"
        size="lg"
        busy={busy}
        disabled={!supported}
        className="min-h-14 w-full gap-3"
      >
        {!busy && <KeyRound aria-hidden size={18} />}
        {w.signIn}
      </Button>
      <Link
        to="/recover"
        search={{ language }}
        className="flex min-h-11 items-center self-center font-medium text-primary-fg underline underline-offset-4"
      >
        {w.lost}
      </Link>
    </form>
  );
}
