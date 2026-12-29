// SPDX-License-Identifier: AGPL-3.0-only

import { createClient } from "@connectrpc/connect";
import { useQuery, useTransport } from "@connectrpc/connect-query";
import { AccountService, type Passkey } from "@innkeeper/api";
import { Button, Card, Field, Notice } from "@innkeeper/ui";
import { KeyRound, Plus } from "lucide-react";
import { type FormEvent, useState } from "react";
import { errorMessage } from "../../lib/errors.ts";
import { formatTime } from "../../lib/format.ts";
import { useCurrentUser } from "../../lib/session.ts";
import { StepUpCancelled } from "../../lib/stepup.ts";
import { createPasskey, passkeysSupported } from "../../lib/webauthn.ts";
import { useStepUp } from "../StepUp.tsx";
import { FirstPasskeyNotice } from "./FirstPasskey.tsx";

/** The signed-in user's passkeys: list, add, rename and remove. */
export function PasskeyList() {
  const { data, error, isPending, refetch } = useQuery(AccountService.method.listPasskeys);
  const { data: me } = useCurrentUser();
  const passkeys = data?.passkeys ?? [];

  return (
    <Card title="Passkeys">
      <div className="flex flex-col gap-4">
        <p className="text-fg-muted">
          Passkeys sign you in to this panel. Keep at least two, on different devices, so losing one
          does not lock you out.
        </p>
        {error && <Notice tone="danger">{errorMessage(error)}</Notice>}
        {isPending && <p className="text-fg-muted">Loading…</p>}
        {passkeys.length > 0 && (
          <ul className="divide-y divide-line rounded-md border border-line">
            {passkeys.map((p) => (
              <PasskeyRow
                key={p.id}
                passkey={p}
                canRemove={passkeys.length > 1}
                onChange={() => void refetch()}
              />
            ))}
          </ul>
        )}
        {data && passkeys.length === 0 && me?.cameFrom ? (
          <FirstPasskeyNotice cameFrom={me.cameFrom} />
        ) : (
          <AddPasskey onAdded={() => void refetch()} />
        )}
      </div>
    </Card>
  );
}

function PasskeyRow({
  passkey,
  canRemove,
  onChange,
}: {
  passkey: Passkey;
  canRemove: boolean;
  onChange: () => void;
}) {
  const transport = useTransport();
  const stepUp = useStepUp();
  const [mode, setMode] = useState<"view" | "rename" | "remove">("view");
  const [name, setName] = useState(passkey.name);
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState<string>();
  const label = passkey.name || "Unnamed passkey";

  async function act(action: () => Promise<unknown>) {
    setBusy(true);
    setError(undefined);
    try {
      await action();
      setMode("view");
      onChange();
    } catch (e) {
      if (!(e instanceof StepUpCancelled)) setError(errorMessage(e));
    } finally {
      setBusy(false);
    }
  }

  const account = createClient(AccountService, transport);
  const rename = (event: FormEvent) => {
    event.preventDefault();
    void act(() => account.renamePasskey({ id: passkey.id, name }));
  };
  const remove = () => void act(() => stepUp(() => account.deletePasskey({ id: passkey.id })));

  return (
    <li className="flex flex-col gap-3 p-3">
      <div className="flex flex-wrap items-center gap-3">
        <KeyRound aria-hidden size={18} className="text-fg-muted" />
        <div className="min-w-0 flex-1">
          <p className="font-medium">{label}</p>
          <p className="text-xs text-fg-muted">
            Added {formatTime(passkey.createdAt)} · Last used {formatTime(passkey.lastUsedAt)}
          </p>
        </div>
        {mode === "view" && (
          <div className="flex gap-2">
            <Button onClick={() => setMode("rename")} aria-label={`Rename ${label}`}>
              Rename
            </Button>
            <Button
              onClick={() => setMode("remove")}
              disabled={!canRemove}
              aria-label={`Remove ${label}`}
              title={canRemove ? undefined : "Add another passkey before removing this one"}
            >
              Remove
            </Button>
          </div>
        )}
      </div>
      {mode === "rename" && (
        <form onSubmit={rename} className="flex flex-wrap items-end gap-2">
          <div className="min-w-48 flex-1">
            <Field
              label="Passkey name"
              value={name}
              maxLength={100}
              onChange={(e) => setName(e.target.value)}
            />
          </div>
          <Button type="submit" variant="primary" busy={busy}>
            Save
          </Button>
          <Button onClick={() => setMode("view")} disabled={busy}>
            Cancel
          </Button>
        </form>
      )}
      {mode === "remove" && (
        <div className="flex flex-wrap items-center gap-2">
          <p className="flex-1 text-sm">
            Remove <strong>{label}</strong>? It will no longer sign you in.
          </p>
          <Button variant="danger" busy={busy} onClick={remove}>
            Remove passkey
          </Button>
          <Button onClick={() => setMode("view")} disabled={busy}>
            Keep it
          </Button>
        </div>
      )}
      {error && <Notice tone="danger">{error}</Notice>}
    </li>
  );
}

function AddPasskey({ onAdded }: { onAdded: () => void }) {
  const transport = useTransport();
  const stepUp = useStepUp();
  const [name, setName] = useState("");
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState<string>();
  const supported = passkeysSupported();

  async function add(event: FormEvent) {
    event.preventDefault();
    setBusy(true);
    setError(undefined);
    try {
      const account = createClient(AccountService, transport);
      const begin = await stepUp(() => account.beginAddPasskey({}));
      const credentialJson = await createPasskey(begin.creationOptionsJson);
      await account.finishAddPasskey({ ceremonyId: begin.ceremonyId, credentialJson, name });
      setName("");
      onAdded();
    } catch (e) {
      if (!(e instanceof StepUpCancelled)) setError(errorMessage(e));
    } finally {
      setBusy(false);
    }
  }

  return (
    <form onSubmit={add} className="flex flex-wrap items-end gap-2">
      <div className="min-w-48 flex-1">
        <Field
          label="Name for a new passkey"
          placeholder="For example: Work laptop"
          value={name}
          maxLength={100}
          onChange={(e) => setName(e.target.value)}
        />
      </div>
      <Button type="submit" variant="primary" busy={busy} disabled={!supported}>
        {!busy && <Plus aria-hidden size={14} />}
        Add a passkey
      </Button>
      {error && (
        <div className="w-full">
          <Notice tone="danger">{error}</Notice>
        </div>
      )}
    </form>
  );
}
