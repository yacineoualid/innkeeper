// SPDX-License-Identifier: AGPL-3.0-only

import { createClient } from "@connectrpc/connect";
import { useQuery, useTransport } from "@connectrpc/connect-query";
import { AccountService, type Passkey } from "@innkeeper/api";
import { Button, Card, Field, Notice } from "@innkeeper/ui";
import { KeyRound, Plus } from "lucide-react";
import { type FormEvent, useState } from "react";
import { errorMessage } from "../../lib/errors.ts";
import { askedWhen } from "../../lib/people.ts";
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
    <Card title="How you sign in">
      <div className="flex flex-col gap-4 text-sm">
        <p className="text-fg-muted">
          With a passkey: your finger, your face, or the code of the device. Keep two, on different
          devices, so that losing one does not lock you out.
        </p>
        {error && <Notice tone="danger">{errorMessage(error)}</Notice>}
        {isPending && <p className="text-fg-muted">Loading…</p>}
        {passkeys.length > 0 && (
          <ul aria-label="Your passkeys" className="divide-y divide-line border-y border-line">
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
    <li className="flex flex-col gap-3 py-3">
      <div className="flex flex-wrap items-center gap-x-4 gap-y-2">
        <KeyRound aria-hidden size={20} className="shrink-0 text-fg-muted" />
        <div className="min-w-0 flex-[1_1_10rem]">
          <p className="font-medium [overflow-wrap:anywhere]">{label}</p>
          <p className="text-fg-muted">{usedWhen(passkey)}</p>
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
              label="Its name"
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
  const [open, setOpen] = useState(false);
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
      setOpen(false);
      onAdded();
    } catch (e) {
      if (!(e instanceof StepUpCancelled)) setError(errorMessage(e));
    } finally {
      setBusy(false);
    }
  }
  if (!open) {
    return (
      <div>
        <Button disabled={!supported} onClick={() => setOpen(true)}>
          <Plus aria-hidden size={14} />
          Add a passkey
        </Button>
        {!supported && (
          <p className="mt-2 text-fg-muted">This browser has no passkeys. Try another one.</p>
        )}
      </div>
    );
  }
  return (
    <form
      aria-label="Add a passkey"
      onSubmit={add}
      className="flex flex-col gap-3 rounded-md border border-line p-4"
    >
      <Field
        label="What do you call it?"
        hint="Such as the name of the device: Work laptop."
        // Whoever adds one goes on writing.
        autoFocus
        value={name}
        maxLength={100}
        onChange={(e) => setName(e.target.value)}
      />
      {error && <Notice tone="danger">{error}</Notice>}
      <div className="flex flex-wrap gap-2">
        <Button type="submit" variant="primary" busy={busy}>
          Add it
        </Button>
        <Button disabled={busy} onClick={() => setOpen(false)}>
          Cancel
        </Button>
      </div>
    </form>
  );
}

/** When it was used last, or since when it is there. */
function usedWhen({ createdAt, lastUsedAt }: Passkey): string {
  if (lastUsedAt) return `Used ${askedWhen(lastUsedAt)}`;
  return createdAt ? `Added ${askedWhen(createdAt)}, and not used yet` : "";
}
