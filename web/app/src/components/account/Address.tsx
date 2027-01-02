// SPDX-License-Identifier: AGPL-3.0-only

import { createClient } from "@connectrpc/connect";
import { useTransport } from "@connectrpc/connect-query";
import { AccountService } from "@innkeeper/api";
import { Badge, Button, Card, Field, Notice } from "@innkeeper/ui";
import { type FormEvent, useState } from "react";
import { errorMessage } from "../../lib/errors.ts";
import { useCurrentUser } from "../../lib/session.ts";
import { StepUpCancelled } from "../../lib/stepup.ts";
import { useStepUp } from "../StepUp.tsx";

/**
 * Asks whoever has not shown yet that their address is theirs to do so, and lets them correct it
 * (ADR-0051, decision 20).
 */
export function AddressNotice({
  email,
  asked = true,
}: {
  email: string;
  /** Whether an email went there when the account was made. */
  asked?: boolean;
}) {
  return (
    <Notice tone="warning" title={`Is ${email} your address?`}>
      <div className="flex flex-col gap-3">
        <p>
          {asked
            ? "We sent an email there. Open the link in it, in this browser."
            : "Have an email sent there, and open the link in it, in this browser."}{" "}
          Until then, the address does not let you back in if you lose your passkeys.
        </p>
        <Links email={email} confirmed={false} asked={asked} />
      </div>
    </Notice>
  );
}

/** One's address, on the page of one's account. */
export function AddressCard() {
  const { data } = useCurrentUser();
  if (!data?.user) return null;
  const { user, emailConfirmed, emailHere } = data;
  return (
    <Card title="Your email address">
      <div className="flex flex-col gap-4">
        <div className="flex flex-wrap items-center gap-3">
          <p className="font-medium break-all">{user.email}</p>
          {emailConfirmed ? (
            <Badge tone="success">Yours</Badge>
          ) : (
            <Badge tone="warning">Not confirmed</Badge>
          )}
        </div>
        <p className="text-sm text-fg-muted">
          {emailConfirmed
            ? `It lets you back in if you lose your passkeys, and emails about your account go there.${emailHere ? " An address elsewhere would be safer: the mail of this one is on a server here, and does not come while that is away." : ""}`
            : "Nobody has opened a link yet that we sent there. Until then, it does not let you back in if you lose your passkeys."}
        </p>
        <Links email={user.email} confirmed={emailConfirmed} />
      </div>
    </Card>
  );
}

function Links({
  email,
  confirmed,
  asked = true,
}: {
  email: string;
  confirmed: boolean;
  asked?: boolean;
}) {
  const transport = useTransport();
  const stepUp = useStepUp();
  const [changing, setChanging] = useState(false);
  const [next, setNext] = useState("");
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState<string>();
  const [sent, setSent] = useState<string>();
  const client = createClient(AccountService, transport);

  async function send(to: string, ask: () => Promise<unknown>) {
    setBusy(true);
    setError(undefined);
    setSent(undefined);
    try {
      await stepUp(ask);
      setSent(to);
      setChanging(false);
      setNext("");
    } catch (e) {
      if (!(e instanceof StepUpCancelled)) setError(errorMessage(e));
    } finally {
      setBusy(false);
    }
  }

  function change(event: FormEvent) {
    event.preventDefault();
    const to = next.trim();
    void send(to, () => client.changeAddress({ email: to }));
  }

  return (
    <div className="flex flex-col gap-3">
      <p role="status" className={sent ? undefined : "sr-only"}>
        {sent &&
          (sent === email
            ? `An email is on its way to ${sent}. Only the link in the newest one works.`
            : `An email is on its way to ${sent}. It is your address once you open the link in it, in this browser.`)}
      </p>
      {error && <Notice tone="danger">{error}</Notice>}
      {changing ? (
        <form onSubmit={change} className="flex flex-col gap-3">
          <Field
            label="Your address"
            type="email"
            autoComplete="email"
            required
            value={next}
            onChange={(e) => setNext(e.target.value)}
          />
          <div className="flex flex-wrap gap-2">
            <Button type="submit" variant="primary" busy={busy}>
              Send a link there
            </Button>
            <Button onClick={() => setChanging(false)}>Cancel</Button>
          </div>
        </form>
      ) : (
        <div className="flex flex-wrap gap-2">
          {!confirmed && (
            <Button busy={busy} onClick={() => void send(email, () => client.sendAddressLink({}))}>
              {asked || sent ? "Send the email again" : "Send the email"}
            </Button>
          )}
          <Button disabled={busy} onClick={() => setChanging(true)}>
            {confirmed ? "Use another address" : "It is another one"}
          </Button>
        </div>
      )}
    </div>
  );
}
