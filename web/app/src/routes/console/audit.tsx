// SPDX-License-Identifier: AGPL-3.0-only

import { createFileRoute } from "@tanstack/react-router";
import { AuditLog } from "../../components/audit/AuditLog.tsx";
import { Notice } from "../../components/Form.tsx";
import { can, Permission, useCurrentUser } from "../../lib/session.ts";

export const Route = createFileRoute("/console/audit")({ component: AuditPage });

function AuditPage() {
  const me = useCurrentUser().data;
  return (
    <div className="flex flex-col gap-6">
      <h1 className="text-2xl font-semibold">Audit log</h1>
      {can(me, Permission.AuditRead) ? (
        <AuditLog />
      ) : (
        <Notice tone="warning">Your role does not include the audit log.</Notice>
      )}
    </div>
  );
}
