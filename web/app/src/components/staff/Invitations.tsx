// SPDX-License-Identifier: AGPL-3.0-only

import { createClient } from "@connectrpc/connect";
import { useQuery, useTransport } from "@connectrpc/connect-query";
import { type CreateInvitationResponse, type Role, TeamService } from "@innkeeper/api";
import { Check, Copy, UserPlus } from "lucide-react";
import { type FormEvent, useState } from "react";
import { errorMessage } from "../../lib/errors.ts";
import { formatTime } from "../../lib/format.ts";
import { StepUpCancelled } from "../../lib/stepup.ts";
import { Card } from "../AreaShell.tsx";
import { Button, Field, Notice, SelectField } from "../Form.tsx";
import { useStepUp } from "../StepUp.tsx";

/** Pending invitations, and for managers a form to invite someone. */
export function Invitations({ roles, canManage }: { roles: Role[]; canManage: boolean }) {
  const transport = useTransport();
  const { data, error, refetch } = useQuery(TeamService.method.listInvitations);
  const [busy, setBusy] = useState<string>();
  const [actionError, setActionError] = useState<string>();
  const roleName = (id: string) => roles.find((r) => r.id === id)?.name ?? id;
  const invitations = data?.invitations ?? [];

  async function revoke(id: string) {
    setBusy(id);
    setActionError(undefined);
    try {
      await createClient(TeamService, transport).revokeInvitation({ id });
      await refetch();
    } catch (e) {
      setActionError(errorMessage(e));
    } finally {
      setBusy(undefined);
    }
  }

  return (
    <Card title="Invitations">
      <div className="flex flex-col gap-4">
        {canManage && <InviteForm roles={roles} onInvited={() => void refetch()} />}
        {error && <Notice tone="danger">{errorMessage(error)}</Notice>}
        {actionError && <Notice tone="danger">{actionError}</Notice>}
        {invitations.length === 0 ? (
          <p className="text-fg-muted">No pending invitations.</p>
        ) : (
          <ul className="divide-y divide-line rounded-md border border-line">
            {invitations.map((inv) => (
              <li key={inv.id} className="flex flex-wrap items-center gap-3 p-3">
                <div className="min-w-0 flex-1">
                  <p className="font-medium">
                    {inv.email} · {roleName(inv.role)}
                  </p>
                  <p className="text-xs text-fg-muted">
                    Invited by {inv.inviter?.name ?? "a former member"} on{" "}
                    {formatTime(inv.createdAt)} · Expires {formatTime(inv.expiresAt)}
                  </p>
                </div>
                {canManage && (
                  <Button
                    busy={busy === inv.id}
                    disabled={busy !== undefined}
                    onClick={() => void revoke(inv.id)}
                    aria-label={`Cancel the invitation for ${inv.email}`}
                  >
                    Cancel invitation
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

/** Invites an email address with a role and shows the one-time link. */
export function InviteForm({ roles, onInvited }: { roles: Role[]; onInvited: () => void }) {
  const transport = useTransport();
  const stepUp = useStepUp();
  const [email, setEmail] = useState("");
  const [role, setRole] = useState("support");
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState<string>();
  const [created, setCreated] = useState<CreateInvitationResponse>();

  async function invite(event: FormEvent) {
    event.preventDefault();
    setBusy(true);
    setError(undefined);
    setCreated(undefined);
    try {
      const team = createClient(TeamService, transport);
      setCreated(await stepUp(() => team.createInvitation({ email, role })));
      setEmail("");
      onInvited();
    } catch (e) {
      if (!(e instanceof StepUpCancelled)) setError(errorMessage(e));
    } finally {
      setBusy(false);
    }
  }

  const description = roles.find((r) => r.id === role)?.description;
  return (
    <div className="flex flex-col gap-3">
      <form onSubmit={invite} className="grid gap-3 sm:grid-cols-[1fr_14rem_auto] sm:items-end">
        <Field
          label="Email address"
          type="email"
          required
          value={email}
          onChange={(e) => setEmail(e.target.value)}
        />
        <SelectField label="Role" value={role} onChange={(e) => setRole(e.target.value)}>
          {roles.map((r) => (
            <option key={r.id} value={r.id}>
              {r.name}
            </option>
          ))}
        </SelectField>
        <Button type="submit" variant="primary" busy={busy}>
          {!busy && <UserPlus aria-hidden size={14} />}
          Invite
        </Button>
      </form>
      {description && <p className="text-xs text-fg-muted">{description}</p>}
      {error && <Notice tone="danger">{error}</Notice>}
      {created?.invitation && <InvitationLink email={created.invitation.email} url={created.url} />}
    </div>
  );
}

function InvitationLink({ email, url }: { email: string; url: string }) {
  const [copied, setCopied] = useState(false);
  async function copy() {
    await navigator.clipboard.writeText(url);
    setCopied(true);
  }
  return (
    <Notice tone="info">
      <div className="flex flex-col gap-2">
        <p>
          Send this link to <strong>{email}</strong>. It works once, for 7 days, and is shown only
          now.
        </p>
        <div className="flex gap-2">
          <input
            readOnly
            aria-label="Invitation link"
            value={url}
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
