// SPDX-License-Identifier: AGPL-3.0-only

import { createClient } from "@connectrpc/connect";
import { useQuery, useTransport } from "@connectrpc/connect-query";
import { type SshKey, SshKeyService } from "@innkeeper/api";
import { Aside, Badge, Button, Card, Field, Notice, TextArea } from "@innkeeper/ui";
import { type FormEvent, useState } from "react";
import { errorMessage } from "../../lib/errors.ts";
import { formatTime } from "../../lib/format.ts";
import { isStaff, useCurrentUser } from "../../lib/session.ts";
import { checkKeyName, checkPublicKey, sshCommand, sshKeyTypeLabel } from "../../lib/ssh.ts";
import { StepUpCancelled } from "../../lib/stepup.ts";
import { useStepUp } from "../StepUp.tsx";
import { CopyField } from "./CopyField.tsx";

/** How to sign in to a project's user over SSH and SFTP, and its keys (ADR-0024). */
export function SshKeys({ projectId, canManage }: { projectId: string; canManage: boolean }) {
  const staff = isStaff(useCurrentUser().data);
  const { data, error, isPending, refetch } = useQuery(SshKeyService.method.listSshKeys, {
    projectId,
  });
  const [adding, setAdding] = useState(false);
  const conn = data?.connection;
  const keys = data?.keys ?? [];
  return (
    <Card
      title="With a key (SSH and SFTP)"
      description="Keys take the place of passwords. They open all files of the project, and the command line."
    >
      <div className="flex flex-col gap-4">
        {error && <Notice tone="danger">{errorMessage(error)}</Notice>}
        {isPending && <p className="text-fg-muted">Loading…</p>}
        {conn && (
          <div className="flex flex-col gap-2 text-sm">
            {conn.host ? (
              <>
                <CopyField
                  label="SSH command"
                  value={sshCommand(conn.user, conn.host, conn.port)}
                />
                <p className="text-xs text-fg-muted">
                  For SFTP: host <span className="font-mono">{conn.host}</span>, port{" "}
                  {conn.port || 22}, user <span className="font-mono">{conn.user}</span>, and your
                  key. There are no passwords.
                </p>
                {conn.hostKeys.length > 0 && (
                  <details className="text-xs text-fg-muted">
                    <summary className="cursor-pointer underline underline-offset-4">
                      The first time you connect
                    </summary>
                    <p className="pt-2">
                      Check that the server shows one of these fingerprints. Then nobody stands
                      between you and it:
                    </p>
                    <ul aria-label="Server's host keys" className="mt-1 flex flex-col gap-0.5">
                      {conn.hostKeys.map((k) => (
                        <li key={k} className="font-mono break-all">
                          {k}
                        </li>
                      ))}
                    </ul>
                  </details>
                )}
              </>
            ) : (
              <p className="text-xs text-fg-muted">
                {staff
                  ? "Add the server's public IPv4 address in the settings to see where to connect."
                  : "Ask your host for the address of the server to connect to."}
              </p>
            )}
          </div>
        )}
        {data && keys.length === 0 && (
          <p className="text-sm text-fg-muted">
            No keys yet. Add the public key of each computer or service that signs in.
          </p>
        )}
        {keys.length > 0 && (
          <ul aria-label="SSH keys" className="divide-y divide-line">
            {keys.map((k) => (
              <KeyItem key={k.id} sshKey={k} canManage={canManage} onChange={refetch} />
            ))}
          </ul>
        )}
        {canManage && data && (
          <div>
            <Button onClick={() => setAdding(true)}>Add a key</Button>
          </div>
        )}
      </div>
      {adding && (
        <Aside
          open
          title="Add a key"
          description="The public half of it. The private one never leaves the computer that it is on."
          onClose={() => setAdding(false)}
        >
          <NewKey
            projectId={projectId}
            onAdded={async () => {
              await refetch();
              setAdding(false);
            }}
            onClose={() => setAdding(false)}
          />
        </Aside>
      )}
    </Card>
  );
}

function KeyItem({
  sshKey: k,
  canManage,
  onChange,
}: {
  sshKey: SshKey;
  canManage: boolean;
  onChange: () => Promise<unknown>;
}) {
  const transport = useTransport();
  const [removing, setRemoving] = useState(false);
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState<string>();

  async function remove() {
    setBusy(true);
    setError(undefined);
    try {
      await createClient(SshKeyService, transport).removeSshKey({ id: k.id });
      await onChange();
    } catch (e) {
      setError(errorMessage(e));
      setBusy(false);
    }
  }

  return (
    <li className="flex flex-col gap-2 py-3">
      <div className="flex flex-wrap items-center justify-between gap-3">
        <div className="flex flex-wrap items-center gap-2">
          <h3 className="font-medium break-all">{k.name}</h3>
          <Badge tone="neutral">{sshKeyTypeLabel(k.type)}</Badge>
        </div>
        {canManage &&
          (removing ? (
            <div className="flex gap-2">
              <Button variant="danger" busy={busy} onClick={() => void remove()}>
                Remove key
              </Button>
              <Button onClick={() => setRemoving(false)} disabled={busy}>
                Keep
              </Button>
            </div>
          ) : (
            <Button aria-label={`Remove the key ${k.name}`} onClick={() => setRemoving(true)}>
              Remove
            </Button>
          ))}
      </div>
      <p className="font-mono text-xs break-all text-fg-muted">{k.fingerprint}</p>
      <p className="text-xs text-fg-muted">
        Added {k.createdBy ? `by ${k.createdBy} ` : ""}
        {formatTime(k.createdAt)}.
      </p>
      {removing && (
        <p className="text-sm">
          The key stops signing in once the server applies the change. Sessions already open
          continue.
        </p>
      )}
      {error && <Notice tone="danger">{error}</Notice>}
    </li>
  );
}

function NewKey({
  projectId,
  onAdded,
  onClose,
}: {
  projectId: string;
  onAdded: () => Promise<unknown>;
  onClose: () => void;
}) {
  const transport = useTransport();
  const stepUp = useStepUp();
  const [name, setName] = useState("");
  const [publicKey, setPublicKey] = useState("");
  const [nameError, setNameError] = useState<string>();
  const [keyError, setKeyError] = useState<string>();
  const [error, setError] = useState<string>();
  const [busy, setBusy] = useState(false);

  async function add(event: FormEvent) {
    event.preventDefault();
    const n = checkKeyName(name);
    const k = checkPublicKey(publicKey);
    setNameError(n);
    setKeyError(k);
    setError(undefined);
    if (n || k) return;
    setBusy(true);
    try {
      await stepUp(() =>
        createClient(SshKeyService, transport).addSshKey({
          projectId,
          name: name.trim(),
          publicKey: publicKey.trim(),
        }),
      );
      setName("");
      setPublicKey("");
      await onAdded();
    } catch (e) {
      if (!(e instanceof StepUpCancelled)) setError(errorMessage(e));
    } finally {
      setBusy(false);
    }
  }

  return (
    <form
      aria-label="New SSH key"
      onSubmit={(e) => void add(e)}
      noValidate
      className="flex flex-col gap-3"
    >
      <Field
        label="Name"
        value={name}
        onChange={(e) => setName(e.target.value)}
        hint="Such as the computer or service it is on."
        error={nameError}
        maxLength={64}
        autoComplete="off"
      />
      <TextArea
        label="Public key"
        value={publicKey}
        onChange={(e) => setPublicKey(e.target.value)}
        hint="The contents of a .pub file, such as ~/.ssh/id_ed25519.pub. Never the private key. Ed25519, ECDSA, security keys, or RSA of at least 2048 bits."
        error={keyError}
        rows={3}
        spellCheck={false}
        autoCapitalize="none"
        autoComplete="off"
        className="font-mono text-xs"
      />
      {error && <Notice tone="danger">{error}</Notice>}
      <div className="flex flex-wrap gap-2">
        <Button type="submit" variant="primary" busy={busy}>
          Add key
        </Button>
        <Button disabled={busy} onClick={onClose}>
          Cancel
        </Button>
      </div>
    </form>
  );
}
