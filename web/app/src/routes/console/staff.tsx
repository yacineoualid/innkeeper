// SPDX-License-Identifier: AGPL-3.0-only

import { useQuery } from "@connectrpc/connect-query";
import { TeamService } from "@innkeeper/api";
import { createFileRoute } from "@tanstack/react-router";
import { Card } from "../../components/AreaShell.tsx";
import { Notice } from "../../components/Form.tsx";
import { Invitations } from "../../components/staff/Invitations.tsx";
import { MemberList } from "../../components/staff/MemberList.tsx";
import { errorMessage } from "../../lib/errors.ts";
import { can, Permission, useCurrentUser } from "../../lib/session.ts";

export const Route = createFileRoute("/console/staff")({ component: StaffPage });

function StaffPage() {
  const me = useCurrentUser().data;
  const roles = useQuery(
    TeamService.method.listRoles,
    {},
    { enabled: can(me, Permission.StaffRead) },
  );

  if (!can(me, Permission.StaffRead)) {
    return <Notice tone="warning">Your role does not include the staff list.</Notice>;
  }
  const canManage = can(me, Permission.StaffManage);
  const list = roles.data?.roles ?? [];

  return (
    <div className="flex flex-col gap-6">
      <h1 className="text-2xl font-semibold">Staff and roles</h1>
      {roles.error && <Notice tone="danger">{errorMessage(roles.error)}</Notice>}
      <MemberList roles={list} myId={me?.user?.id ?? ""} canManage={canManage} />
      <Invitations roles={list} canManage={canManage} />
      <Card title="Roles">
        <dl className="grid gap-x-6 gap-y-2 sm:grid-cols-[max-content_1fr]">
          {list.map((r) => (
            <div key={r.id} className="contents">
              <dt className="font-medium">{r.name}</dt>
              <dd className="text-fg-muted">{r.description}</dd>
            </div>
          ))}
        </dl>
      </Card>
    </div>
  );
}
