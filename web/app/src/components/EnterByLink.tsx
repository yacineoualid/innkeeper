// SPDX-License-Identifier: AGPL-3.0-only

import { createClient } from "@connectrpc/connect";
import { useTransport } from "@connectrpc/connect-query";
import { AuthService } from "@innkeeper/api";
import { Button, Notice } from "@innkeeper/ui";
import { Link } from "@tanstack/react-router";
import { useCallback, useEffect, useRef, useState } from "react";
import { errorMessage } from "../lib/errors.ts";
import { formCard } from "./front/Doorway.tsx";

/**
 * Lets somebody in with the link that a program got for them (ADR-0065). If somebody else is signed
 * in in this browser, it asks first: a link that others send must not sign them out unnoticed.
 */
export function EnterByLink({
  token,
  onEntered,
}: {
  token: string;
  onEntered: (projectId: string) => void;
}) {
  const transport = useTransport();
  const asked = useRef("");
  const [other, setOther] = useState<string>();
  const [error, setError] = useState<string>();
  const [busy, setBusy] = useState(false);

  const enter = useCallback(
    async (instead: boolean) => {
      setBusy(true);
      setError(undefined);
      try {
        const res = await createClient(AuthService, transport).enterByLink({ token, instead });
        if (res.user) onEntered(res.projectId);
        else setOther(res.signedInAs);
      } catch (e) {
        setOther(undefined);
        setError(errorMessage(e));
      } finally {
        setBusy(false);
      }
    },
    [transport, token, onEntered],
  );

  useEffect(() => {
    // Once for each link: it works only once.
    if (token === "" || asked.current === token) return;
    asked.current = token;
    void enter(false);
  }, [token, enter]);

  if (token === "" || error)
    return (
      <div className="flex flex-col gap-4">
        <Notice tone="warning" title="This link does not work any more">
          It is good once, and for a minute. Go back to where you came from, and click there again.
        </Notice>
        {error && <p className="text-sm text-fg-muted">{error}</p>}
        <p className="text-sm">
          If you have a passkey here, you can{" "}
          <Link to="/sign-in" className="underline underline-offset-4">
            sign in with it
          </Link>
          .
        </p>
      </div>
    );
  if (other !== undefined)
    return (
      <div className="flex flex-col gap-4">
        <p className={formCard}>
          <strong>{other}</strong> is signed in here in this browser. If you go on, they are signed
          out, and you see the panel of the customer for whom you came.
        </p>
        <div className="grid items-center gap-3">
          <Button variant="primary" size="lg" busy={busy} onClick={() => void enter(true)}>
            Go on
          </Button>
          <Link to="/" className="justify-self-center py-2 underline underline-offset-4">
            Stay as {other}
          </Link>
        </div>
      </div>
    );
  return (
    <p role="status" className="text-center text-fg-muted">
      One moment…
    </p>
  );
}
