// SPDX-License-Identifier: AGPL-3.0-only

import { createClient } from "@connectrpc/connect";
import { useQuery, useTransport } from "@connectrpc/connect-query";
import { RecoveryService } from "@innkeeper/api";
import { Field, Notice, PrimaryButton } from "@innkeeper/ui";
import { type FormEvent, useState } from "react";
import { errorMessage } from "../lib/errors.ts";
import { formatTime } from "../lib/format.ts";
import { createPasskey, passkeysSupported } from "../lib/webauthn.ts";

/** Adds a new passkey with a recovery link, then calls onRecovered. */
export function RecoverForm({ token, onRecovered }: { token: string; onRecovered: () => void }) {
  const transport = useTransport();
  // Once used, the link is not asked about again: that counts as a wrong one.
  const [used, setUsed] = useState(false);
  const recovery = useQuery(
    RecoveryService.method.getRecovery,
    { token },
    { enabled: token !== "" && !used },
  );
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState<string>();
  const supported = passkeysSupported();

  if (!token) return <AskForLink />;
  if (recovery.isPending) return <p className="text-fg-muted">Checking the link…</p>;
  if (recovery.error) return <Notice tone="danger">{errorMessage(recovery.error)}</Notice>;

  async function recover(event: FormEvent) {
    event.preventDefault();
    setBusy(true);
    setError(undefined);
    try {
      const client = createClient(RecoveryService, transport);
      const begin = await client.beginRecovery({ token });
      const credentialJson = await createPasskey(begin.creationOptionsJson);
      await client.finishRecovery({ ceremonyId: begin.ceremonyId, credentialJson });
      setUsed(true);
      onRecovered();
    } catch (e) {
      setError(errorMessage(e));
    } finally {
      setBusy(false);
    }
  }

  const { name, email, expiresAt } = recovery.data;
  return (
    <form onSubmit={recover} className="flex flex-col gap-4">
      <p>
        Create a new passkey for <strong>{name}</strong> ({email}). Every other session of this
        account will be signed out.
      </p>
      <p className="text-xs text-fg-muted">This link works once, until {formatTime(expiresAt)}.</p>
      {!supported && (
        <Notice tone="warning">
          This browser cannot create passkeys here. Use a current browser, and open the link at the
          panel's own address over HTTPS.
        </Notice>
      )}
      {error && <Notice tone="danger">{error}</Notice>}
      <PrimaryButton busy={busy} disabled={!supported}>
        Create a new passkey
      </PrimaryButton>
    </form>
  );
}

/** Asks for a link by email, where emails can be sent, and says how staff get one. */
function AskForLink() {
  const transport = useTransport();
  const options = useQuery(RecoveryService.method.getRecoveryOptions);
  const [email, setEmail] = useState("");
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState<string>();
  const [asked, setAsked] = useState<string>();

  async function ask(event: FormEvent) {
    event.preventDefault();
    setBusy(true);
    setError(undefined);
    setAsked(undefined);
    try {
      await createClient(RecoveryService, transport).requestRecovery({ email });
      setAsked(email.trim());
    } catch (e) {
      setError(errorMessage(e));
    } finally {
      setBusy(false);
    }
  }

  if (options.isPending) return <p className="text-fg-muted">Loading…</p>;
  if (options.error) return <Notice tone="danger">{errorMessage(options.error)}</Notice>;
  return (
    <div className="flex flex-col gap-5">
      {options.data.emails ? (
        <form onSubmit={ask} className="flex flex-col gap-4">
          <p className="text-sm">
            Enter the email address of your account. You get a link with which you make a new
            passkey.
          </p>
          <Field
            label="Email address"
            type="email"
            required
            autoComplete="email"
            value={email}
            onChange={(e) => setEmail(e.target.value)}
          />
          {error && <Notice tone="danger">{error}</Notice>}
          {asked && (
            <Notice tone="success">
              If <strong className="break-all">{asked}</strong> belongs to an account here, an email
              is on its way. Its link works once, for 30 minutes. Nothing there? Look among the
              unwanted emails, or ask whoever invited you.
            </Notice>
          )}
          <PrimaryButton busy={busy}>Send me a link</PrimaryButton>
        </form>
      ) : (
        <p className="text-sm">
          This installation cannot send emails. Ask whoever runs the server for a link.
        </p>
      )}
      <details className="text-sm">
        <summary className="cursor-pointer font-medium">If you run the server</summary>
        <div className="mt-2 flex flex-col gap-2">
          <p>Owners and other staff get a link from the server itself, as root:</p>
          <pre className="overflow-x-auto rounded-md bg-canvas px-3 py-2 font-mono text-xs">
            sudo -u innkeeper innkeeper-core recovery-url --email you@example.com
          </pre>
        </div>
      </details>
    </div>
  );
}
