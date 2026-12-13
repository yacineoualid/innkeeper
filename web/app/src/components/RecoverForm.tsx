// SPDX-License-Identifier: AGPL-3.0-only

import { createClient } from "@connectrpc/connect";
import { useQuery, useTransport } from "@connectrpc/connect-query";
import { RecoveryService } from "@innkeeper/api";
import { Notice, PrimaryButton } from "@innkeeper/ui";
import { type FormEvent, useState } from "react";
import { errorMessage } from "../lib/errors.ts";
import { formatTime } from "../lib/format.ts";
import { createPasskey, passkeysSupported } from "../lib/webauthn.ts";

/** Adds a new passkey with a recovery link, then calls onRecovered. */
export function RecoverForm({ token, onRecovered }: { token: string; onRecovered: () => void }) {
  const transport = useTransport();
  const recovery = useQuery(
    RecoveryService.method.getRecovery,
    { token },
    { enabled: token !== "" },
  );
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState<string>();
  const supported = passkeysSupported();

  if (!token) {
    return (
      <div className="flex flex-col gap-3 text-sm">
        <p>
          Recovery needs a one-time link. The administrator of the server can create one for your
          account with:
        </p>
        <pre className="overflow-x-auto rounded-md bg-canvas px-3 py-2 font-mono text-xs">
          sudo -u innkeeper innkeeper-core recovery-url --email you@example.com
        </pre>
      </div>
    );
  }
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
