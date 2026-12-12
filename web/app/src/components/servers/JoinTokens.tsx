// SPDX-License-Identifier: AGPL-3.0-only

import { createClient } from "@connectrpc/connect";
import { useQuery, useTransport } from "@connectrpc/connect-query";
import {
  type CreateJoinTokenResponse,
  type JoinToken,
  NodeRole,
  NodeService,
} from "@innkeeper/api";
import { Check, Copy, Plus } from "lucide-react";
import { type FormEvent, useState } from "react";
import { errorMessage } from "../../lib/errors.ts";
import { formatTime } from "../../lib/format.ts";
import { joinCommand, nodeRoles, refreshInterval, roleName } from "../../lib/nodes.ts";
import { StepUpCancelled } from "../../lib/stepup.ts";
import { Card } from "../AreaShell.tsx";
import { Button, Checkbox, Notice } from "../Form.tsx";
import { useStepUp } from "../StepUp.tsx";

/** Open join tokens, and for managers a form to add a server. */
export function JoinTokens({ canManage }: { canManage: boolean }) {
  const transport = useTransport();
  const { data, error, refetch } = useQuery(
    NodeService.method.listJoinTokens,
    {},
    { refetchInterval: (query) => refreshInterval(query.state.data?.joinTokens.length ?? 0) },
  );
  const [busy, setBusy] = useState<string>();
  const [actionError, setActionError] = useState<string>();
  const tokens = data?.joinTokens ?? [];

  async function cancel(id: string) {
    setBusy(id);
    setActionError(undefined);
    try {
      await createClient(NodeService, transport).cancelJoinToken({ id });
      await refetch();
    } catch (e) {
      setActionError(errorMessage(e));
    } finally {
      setBusy(undefined);
    }
  }

  return (
    <Card title={canManage ? "Add a server" : "Join tokens"}>
      <div className="flex flex-col gap-4">
        {canManage && <AddServerForm onCreated={() => void refetch()} />}
        {error && <Notice tone="danger">{errorMessage(error)}</Notice>}
        {actionError && <Notice tone="danger">{actionError}</Notice>}
        <h3 className="text-sm font-medium">Open join tokens</h3>
        {tokens.length === 0 ? (
          <p className="text-fg-muted">No open join tokens.</p>
        ) : (
          <ul
            aria-label="Open join tokens"
            className="divide-y divide-line rounded-md border border-line"
          >
            {tokens.map((t) => (
              <li key={t.id} className="flex flex-wrap items-center gap-3 p-3">
                <div className="min-w-0 flex-1">
                  <p className="font-medium">{t.roles.map(roleName).join(", ")}</p>
                  <p className="text-xs text-fg-muted">{tokenTimeline(t)}</p>
                </div>
                {canManage && (
                  <Button
                    busy={busy === t.id}
                    disabled={busy !== undefined}
                    onClick={() => void cancel(t.id)}
                    aria-label={`Cancel the join token created ${formatTime(t.createdAt)}`}
                  >
                    Cancel token
                  </Button>
                )}
              </li>
            ))}
          </ul>
        )}
      </div>
    </Card>
  );
}

function tokenTimeline(t: JoinToken): string {
  const by = t.createdByName || "root on the server";
  return `Created by ${by} on ${formatTime(t.createdAt)} · Expires ${formatTime(t.expiresAt)}`;
}

/** Picks the new server's roles and shows the command that joins it. */
export function AddServerForm({ onCreated }: { onCreated: () => void }) {
  const transport = useTransport();
  const stepUp = useStepUp();
  const [roles, setRoles] = useState<NodeRole[]>([NodeRole.WEB]);
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState<string>();
  const [created, setCreated] = useState<CreateJoinTokenResponse>();

  function toggle(role: NodeRole, on: boolean) {
    setRoles((current) => (on ? [...current, role] : current.filter((r) => r !== role)));
  }

  async function create(event: FormEvent) {
    event.preventDefault();
    setBusy(true);
    setError(undefined);
    setCreated(undefined);
    // The action can run twice (after a passkey confirmation), so it keeps
    // the roles picked now.
    const picked = [...roles];
    try {
      const nodes = createClient(NodeService, transport);
      setCreated(await stepUp(() => nodes.createJoinToken({ roles: picked })));
      onCreated();
    } catch (e) {
      if (!(e instanceof StepUpCancelled)) setError(errorMessage(e));
    } finally {
      setBusy(false);
    }
  }

  return (
    <div className="flex flex-col gap-3">
      <p className="text-sm text-fg-muted">
        Install the innkeeper-agent package on the new server, then run the command this makes. The
        server must reach this control plane on port 8444.
      </p>
      <form onSubmit={create} className="flex flex-col gap-3">
        <fieldset className="flex flex-col gap-2">
          <legend className="mb-2 text-sm font-medium">Roles of the new server</legend>
          <div className="grid gap-2 sm:grid-cols-2">
            {nodeRoles.map((r) => (
              <Checkbox
                key={r.role}
                label={r.name}
                hint={r.description}
                checked={roles.includes(r.role)}
                onChange={(e) => toggle(r.role, e.target.checked)}
              />
            ))}
          </div>
        </fieldset>
        <div>
          <Button type="submit" variant="primary" busy={busy} disabled={roles.length === 0}>
            {!busy && <Plus aria-hidden size={14} />}
            Create join token
          </Button>
        </div>
        {roles.length === 0 && <p className="text-xs text-fg-muted">Choose at least one role.</p>}
      </form>
      {error && <Notice tone="danger">{error}</Notice>}
      {created && <JoinCommand token={created.token} />}
    </div>
  );
}

function JoinCommand({ token }: { token: string }) {
  const [copied, setCopied] = useState(false);
  const command = joinCommand(token);
  async function copy() {
    await navigator.clipboard.writeText(command);
    setCopied(true);
  }
  return (
    <Notice tone="info">
      <div className="flex flex-col gap-2">
        <p>
          Run this on the new server: it joins the installation and starts the agent. The token
          works once, for one hour, and is shown only now.
        </p>
        <div className="flex gap-2">
          <input
            readOnly
            aria-label="Join command"
            value={command}
            onFocus={(e) => e.target.select()}
            className="min-w-0 flex-1 rounded-md border border-line-strong bg-surface px-2 py-1 font-mono text-xs text-fg"
          />
          <Button onClick={() => void copy()}>
            {copied ? <Check aria-hidden size={14} /> : <Copy aria-hidden size={14} />}
            {copied ? "Copied" : "Copy"}
          </Button>
        </div>
      </div>
    </Notice>
  );
}
