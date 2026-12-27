// SPDX-License-Identifier: AGPL-3.0-only

import { createClient } from "@connectrpc/connect";
import { useTransport } from "@connectrpc/connect-query";
import { AccountService } from "@innkeeper/api";
import { buttonClasses, Notice, PrimaryButton } from "@innkeeper/ui";
import { useState } from "react";
import { type AccountLanguage, accountWords } from "../lib/accountWords.ts";
import { errorMessage } from "../lib/errors.ts";
import { useCurrentUser } from "../lib/session.ts";
import { SignInForm } from "./SignInForm.tsx";

/**
 * Shows with the link of an email that an address is the signed-in person's (ADR-0051,
 * decision 20). Whoever gets the email without having an account here cannot do so by mistake.
 */
export function ConfirmAddress({
  token,
  email,
  language,
}: {
  token: string;
  /** To which the email went, if that is known. */
  email?: string;
  language: AccountLanguage;
}) {
  const w = accountWords[language];
  const transport = useTransport();
  const me = useCurrentUser();
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState<string>();
  const [done, setDone] = useState<string>();

  async function confirm() {
    setBusy(true);
    setError(undefined);
    try {
      const res = await createClient(AccountService, transport).confirmAddress({ token });
      // Nothing is asked again: the link is used up, and the panel is another page.
      setDone(res.email);
    } catch (e) {
      setError(errorMessage(e));
    } finally {
      setBusy(false);
    }
  }

  if (!token) return <p>{w.noLink}</p>;
  if (done) {
    return (
      <div className="flex flex-col gap-4">
        <p role="status">{w.confirmed(done)}</p>
        <a href="/" className={buttonClasses({ variant: "primary" })}>
          {w.toPanel}
        </a>
      </div>
    );
  }
  if (me.isPending) return <p className="text-fg-muted">{w.checking}</p>;
  const signedIn = me.data?.user;
  return (
    <div className="flex flex-col gap-4">
      {email && <p>{w.confirmText(email)}</p>}
      <p className="text-sm text-fg-muted">{w.confirmWhy}</p>
      {error && <Notice tone="danger">{error}</Notice>}
      {signedIn && !error ? (
        <PrimaryButton type="button" busy={busy} onClick={() => void confirm()}>
          {w.confirm}
        </PrimaryButton>
      ) : (
        <>
          {!signedIn && <p className="text-sm">{w.confirmSignIn}</p>}
          <SignInForm label={w.signIn} lost={w.lost} onSignedIn={() => void confirm()} />
        </>
      )}
    </div>
  );
}
