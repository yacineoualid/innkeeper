// SPDX-License-Identifier: AGPL-3.0-only

import { createClient } from "@connectrpc/connect";
import { useQuery, useTransport } from "@connectrpc/connect-query";
import { SetupService } from "@innkeeper/api";
import { Field, Notice, PrimaryButton } from "@innkeeper/ui";
import { Link } from "@tanstack/react-router";
import { type FormEvent, useState } from "react";
import { errorMessage } from "../lib/errors.ts";
import { createPasskey, passkeysSupported } from "../lib/webauthn.ts";

/**
 * Creates the first administrator with the setup token from the setup URL,
 * then calls onCreated. The administrator is signed in at that point.
 */
export function SetupForm({ token, onCreated }: { token: string; onCreated: () => void }) {
  const transport = useTransport();
  const state = useQuery(SetupService.method.getSetupState);
  const [name, setName] = useState("");
  const [email, setEmail] = useState("");
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState<string>();
  const supported = passkeysSupported();

  if (state.isPending) return <p className="text-fg-muted">Checking this installation…</p>;
  if (state.error) return <Notice tone="danger">{errorMessage(state.error)}</Notice>;
  if (!state.data.needsFirstAdmin) {
    return (
      <div className="flex flex-col gap-4">
        <p>This installation already has an administrator.</p>
        <Link to="/sign-in" className="font-medium text-primary-fg underline underline-offset-4">
          Go to sign-in
        </Link>
      </div>
    );
  }
  if (!token) {
    return (
      <div className="flex flex-col gap-3 text-sm">
        <p>
          Setup needs the one-time link that the control plane writes to its log when it starts. To
          get a new link, run this on the server:
        </p>
        <pre className="overflow-x-auto rounded-md bg-canvas px-3 py-2 font-mono text-xs">
          sudo -u innkeeper innkeeper-core setup-url
        </pre>
        <p className="text-fg-muted">
          The link is valid for 24 hours, and a new link replaces the old one.
        </p>
      </div>
    );
  }

  async function create(event: FormEvent) {
    event.preventDefault();
    setBusy(true);
    setError(undefined);
    try {
      const setup = createClient(SetupService, transport);
      const begin = await setup.beginCreateFirstAdmin({ setupToken: token, name, email });
      const credentialJson = await createPasskey(begin.creationOptionsJson);
      await setup.finishCreateFirstAdmin({ ceremonyId: begin.ceremonyId, credentialJson });
      onCreated();
    } catch (e) {
      setError(errorMessage(e));
    } finally {
      setBusy(false);
    }
  }

  return (
    <form onSubmit={create} className="flex flex-col gap-4">
      {!supported && (
        <Notice tone="warning">
          This browser cannot create passkeys here. Use a current browser, and open the setup link
          at the panel's own address over HTTPS.
        </Notice>
      )}
      <Field
        label="Your name"
        autoComplete="name"
        required
        maxLength={100}
        value={name}
        onChange={(e) => setName(e.target.value)}
      />
      <Field
        label="Email address"
        type="email"
        autoComplete="email"
        required
        value={email}
        onChange={(e) => setEmail(e.target.value)}
        hint="Used to name your passkey and for notices about this installation."
      />
      {error && <Notice tone="danger">{error}</Notice>}
      <PrimaryButton busy={busy} disabled={!supported}>
        Create passkey and continue
      </PrimaryButton>
      <p className="text-xs text-fg-muted">
        Your browser or phone will ask you to create a passkey. You will use it to sign in; there is
        no password.
      </p>
    </form>
  );
}
