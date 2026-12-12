// SPDX-License-Identifier: AGPL-3.0-only

import { createClient } from "@connectrpc/connect";
import { useQuery, useTransport } from "@connectrpc/connect-query";
import { type Member, type Role, TeamService } from "@innkeeper/api";
import { useState } from "react";
import { errorMessage } from "../../lib/errors.ts";
import { formatTime } from "../../lib/format.ts";
import { StepUpCancelled } from "../../lib/stepup.ts";
import { Card } from "../AreaShell.tsx";
import { Button, Notice } from "../Form.tsx";
import { useStepUp } from "../StepUp.tsx";

/** The staff of the installation, with role changes and removal for managers. */
export function MemberList({
  roles,
  myId,
  canManage,
}: {
  roles: Role[];
  myId: string;
  canManage: boolean;
}) {
  const { data, error, isPending, refetch } = useQuery(TeamService.method.listMembers);
  const roleName = (id: string) => roles.find((r) => r.id === id)?.name ?? id;

  return (
    <Card title="Staff">
      {error && <Notice tone="danger">{errorMessage(error)}</Notice>}
      {isPending && <p className="text-fg-muted">Loading…</p>}
      {data && (
        // relative: the sr-only header is absolutely positioned and would
        // otherwise escape this scroll area and widen the page on phones.
        <div className="relative overflow-x-auto">
          <table className="w-full text-left text-sm">
            <thead className="text-xs text-fg-muted">
              <tr>
                <th scope="col" className="py-2 pr-4 font-medium">
                  Name
                </th>
                <th scope="col" className="py-2 pr-4 font-medium">
                  Role
                </th>
                <th scope="col" className="py-2 pr-4 font-medium">
                  Last active
                </th>
                {canManage && (
                  <th scope="col" className="py-2 font-medium">
                    <span className="sr-only">Actions</span>
                  </th>
                )}
              </tr>
            </thead>
            <tbody className="divide-y divide-line">
              {data.members.map((m) => (
                <MemberRow
                  key={m.user?.id}
                  member={m}
                  roles={roles}
                  roleName={roleName(m.role)}
                  editable={canManage && m.user?.id !== myId}
                  showActions={canManage}
                  onChange={refetch}
                />
              ))}
            </tbody>
          </table>
        </div>
      )}
    </Card>
  );
}

function MemberRow({
  member,
  roles,
  roleName,
  editable,
  showActions,
  onChange,
}: {
  member: Member;
  roles: Role[];
  roleName: string;
  editable: boolean;
  showActions: boolean;
  onChange: () => Promise<unknown>;
}) {
  const transport = useTransport();
  const stepUp = useStepUp();
  const [confirming, setConfirming] = useState(false);
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState<string>();
  // The role picked but not yet saved, shown while a passkey is confirmed.
  const [pendingRole, setPendingRole] = useState<string>();
  const user = member.user;
  if (!user) return null;
  const userId = user.id;
  const team = createClient(TeamService, transport);

  async function act(action: () => Promise<unknown>) {
    setBusy(true);
    setError(undefined);
    try {
      await stepUp(action);
      setConfirming(false);
      await onChange();
    } catch (e) {
      if (!(e instanceof StepUpCancelled)) setError(errorMessage(e));
    } finally {
      setBusy(false);
      setPendingRole(undefined);
    }
  }

  function changeRole(role: string) {
    // The action can run twice (after a passkey confirmation), so it keeps
    // the role picked now rather than reading the select again.
    setPendingRole(role);
    void act(() => team.updateMemberRole({ userId, role }));
  }

  return (
    <tr className="align-top">
      <td className="py-2.5 pr-4">
        <p className="font-medium">{user.name}</p>
        <p className="text-xs text-fg-muted">{user.email}</p>
        {error && (
          <div className="mt-2">
            <Notice tone="danger">{error}</Notice>
          </div>
        )}
      </td>
      <td className="py-2.5 pr-4">
        {editable ? (
          <select
            aria-label={`Role of ${user.name}`}
            value={pendingRole ?? member.role}
            disabled={busy}
            onChange={(e) => changeRole(e.target.value)}
            className="rounded-md border border-line-strong bg-surface px-2 py-1 text-sm outline-none focus-visible:ring-2 focus-visible:ring-focus"
          >
            {roles.map((r) => (
              <option key={r.id} value={r.id}>
                {r.name}
              </option>
            ))}
          </select>
        ) : (
          roleName
        )}
      </td>
      <td className="py-2.5 pr-4 text-fg-muted">{formatTime(member.lastActiveAt)}</td>
      {showActions && (
        <td className="py-2.5 text-right">
          {editable &&
            (confirming ? (
              <div className="flex justify-end gap-2">
                <Button
                  variant="danger"
                  busy={busy}
                  onClick={() => void act(() => team.removeMember({ userId }))}
                >
                  Remove {user.name}
                </Button>
                <Button onClick={() => setConfirming(false)} disabled={busy}>
                  Keep
                </Button>
              </div>
            ) : (
              <Button onClick={() => setConfirming(true)} aria-label={`Remove ${user.name}`}>
                Remove
              </Button>
            ))}
        </td>
      )}
    </tr>
  );
}
